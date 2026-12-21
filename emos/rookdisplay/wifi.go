package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// How emOS keeps WiFi (emos/device/em-wifi, emos/init/init.c): its own conf at
// /data/emos/wpa.conf, preferred over Android's, read by a wpa_supplicant that
// init restarts whenever it exits. Setting a network is therefore: write the
// conf, end the supplicant.
const (
	emosWPAConf    = "/data/emos/wpa.conf"
	androidWPAConf = "/data/misc/wifi/wpa_supplicant.conf"
	defaultCtrl    = "/data/misc/wifi/sockets"
)

type network struct {
	ssid     string
	signal   int
	security string // psk, open, or why it cannot be joined
}

func firstExec(paths ...string) string {
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && st.Mode()&0111 != 0 {
			return p
		}
	}
	return ""
}

// ctrlDir is the supplicant's control directory, from the conf it runs on.
func ctrlDir() string {
	for _, conf := range []string{emosWPAConf, androidWPAConf} {
		b, err := os.ReadFile(conf)
		if err != nil {
			continue
		}
		dir := ""
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if v, ok := strings.CutPrefix(line, "ctrl_interface="); ok {
				v = strings.TrimPrefix(v, "DIR=")
				if f := strings.Fields(v); len(f) > 0 && strings.HasPrefix(f[0], "/") {
					dir = f[0]
				}
			}
		}
		if dir != "" {
			return dir
		}
		return defaultCtrl
	}
	return defaultCtrl
}

func wpaCLI(args ...string) (string, error) {
	cli := firstExec("/sbin/wpa_cli", "/system/bin/wpa_cli")
	if cli == "" {
		return "", fmt.Errorf("kein wpa_cli")
	}
	out, err := exec.Command(cli, append([]string{"-p", ctrlDir(), "-iwlan0"}, args...)...).Output()
	return string(out), err
}

// securityOf mirrors em-wifi's security_of: PSK first, because a WPA2/WPA3
// transition network offers both and this radio joins it as WPA2.
func securityOf(flags string) string {
	f := strings.NewReplacer("PSK-SHA256", "PSKSHA256", "FT/PSK", "FTPSK").Replace(flags)
	for _, m := range []string{"-PSK-", "-PSK+", "+PSK-", "+PSK+"} {
		if strings.Contains(f, m) {
			return "psk"
		}
	}
	switch {
	case strings.Contains(f, "SAE"):
		return "WPA3"
	case strings.Contains(f, "EAP"):
		return "Enterprise"
	case strings.Contains(f, "-OWE-"), strings.Contains(f, "-OWE+"), strings.Contains(f, "+OWE"):
		return "OWE"
	case strings.Contains(f, "WEP"):
		return "WEP"
	case strings.Contains(f, "[WPA-"), strings.Contains(f, "[WPA2-"), strings.Contains(f, "[RSN-"):
		return "unbekannt"
	}
	return "open"
}

// unescapeSSID undoes wpa_supplicant's printf_encode.
func unescapeSSID(s string) string {
	var b bytes.Buffer
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'x':
			if i+2 < len(s) {
				if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(v))
					i += 2
					continue
				}
			}
			b.WriteString("\\x")
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'e':
			b.WriteByte(0x1b)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// scanNetworks asks for a scan and returns what the supplicant knows,
// strongest first, one entry per name.
func scanNetworks() ([]network, error) {
	if _, err := wpaCLI("scan"); err != nil {
		return nil, err
	}
	out, err := wpaCLI("scan_results")
	if err != nil {
		return nil, err
	}
	best := map[string]network{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 5)
		if len(f) < 5 || f[4] == "" {
			continue
		}
		sig, err := strconv.Atoi(f[2])
		if err != nil {
			continue
		}
		n := network{ssid: unescapeSSID(f[4]), signal: sig, security: securityOf(f[3])}
		if strings.Trim(n.ssid, "\x00") == "" {
			continue
		}
		if old, ok := best[n.ssid]; !ok || old.signal < n.signal {
			best[n.ssid] = n
		}
	}
	var list []network
	for _, n := range best {
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].signal > list[j].signal })
	return list, nil
}

// validPSK is em-wifi's rule: 8-63 printable ASCII, or 64 hex digits.
func validPSK(p string) bool {
	if len(p) == 64 {
		if _, err := hex.DecodeString(p); err == nil {
			return true
		}
	}
	if len(p) < 8 || len(p) > 63 {
		return false
	}
	for _, c := range []byte(p) {
		if c < ' ' || c > '~' {
			return false
		}
	}
	return true
}

// joinNetwork writes emOS's conf for one network and ends the supplicant, which
// init restarts on the new conf.
func joinNetwork(n network, psk string) error {
	ctrl := ctrlDir()
	var b strings.Builder
	fmt.Fprintf(&b, "ctrl_interface=%s\nupdate_config=1\n", ctrl)
	if firstExec("/sbin/wpa_supplicant") != "" {
		b.WriteString("wowlan_disconnect_on_deinit=1\n")
	}
	fmt.Fprintf(&b, "network={\n        ssid=%s\n", hex.EncodeToString([]byte(n.ssid)))
	keyMgmt := "NONE"
	if n.security == "psk" {
		keyMgmt = "WPA-PSK"
		if _, err := hex.DecodeString(psk); len(psk) == 64 && err == nil {
			fmt.Fprintf(&b, "        psk=%s\n", psk)
		} else {
			// The rule above leaves no quote-escaping to do: the conf reads
			// everything between the first and the LAST quote.
			fmt.Fprintf(&b, "        psk=\"%s\"\n", psk)
		}
	}
	fmt.Fprintf(&b, "        key_mgmt=%s\n        scan_ssid=1\n}\n", keyMgmt)

	if err := os.MkdirAll("/data/emos", 0755); err != nil {
		return err
	}
	tmp := emosWPAConf + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0660); err != nil {
		return err
	}
	_ = os.Chown(tmp, 1010, 1010) // AID_WIFI, as em-wifi does
	if err := os.Rename(tmp, emosWPAConf); err != nil {
		return err
	}
	_, _ = wpaCLI("set", "wowlan_disconnect_on_deinit", "1")
	killByName("wpa_supplicant")
	return nil
}

func killByName(name string) {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/comm")
		if err == nil && strings.TrimSpace(string(b)) == name {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
}

// wifiStatus is the joined network's name and this device's address, each ""
// when there is none.
func wifiStatus() (ssid, ip string) {
	if out, err := wpaCLI("status"); err == nil {
		state := ""
		for _, line := range strings.Split(out, "\n") {
			if v, ok := strings.CutPrefix(line, "ssid="); ok {
				ssid = unescapeSSID(v)
			}
			if v, ok := strings.CutPrefix(line, "wpa_state="); ok {
				state = v
			}
		}
		if state != "COMPLETED" {
			ssid = ""
		}
	}
	if ifc, err := net.InterfaceByName("wlan0"); err == nil {
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				ip = n.IP.String()
			}
		}
	}
	return
}
