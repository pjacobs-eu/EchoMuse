package wifi

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ssidSetValue is an SSID as the value of a `wpa_cli set_network <id> ssid`
// argument: a quoted UTF-8 string whenever that can hold it (the supplicant
// ends a quoted string at its LAST double quote, so `"` and `\` inside are
// literal), hex otherwise for control bytes or non-UTF-8. Same rule as the
// conf line's ssidLine, which now builds on it, so there is one source.
func ssidSetValue(b []byte) string {
	quotable := utf8.Valid(b)
	for _, c := range b {
		if c < 0x20 || c == 0x7f {
			quotable = false
		}
	}
	if quotable {
		return "\"" + string(b) + "\""
	}
	return hex.EncodeToString(b)
}

// pskSetValue is a validated passphrase as a `set_network psk` value: a raw
// 64-hex PSK bare, a passphrase quoted (validate has refused control bytes and
// newlines). Mirrors pskLine.
func pskSetValue(psk string) string {
	if isHexPSK(psk) {
		return strings.ToLower(psk)
	}
	return "\"" + psk + "\""
}

// lastNetworkID is the network id add_network prints: the last line that is a
// bare integer, since wpa_cli may print a banner first.
func lastNetworkID(out string) (string, bool) {
	id := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if _, err := strconv.Atoi(line); err == nil {
			id = line
		}
	}
	return id, id != ""
}

// JoinTransient adds a network to the RUNNING supplicant and selects it,
// WITHOUT touching the stored configuration — no save_config, so a reboot
// forgets it and the device returns to its real network. It is how rescue mode
// (internal/rescue) reaches a device whose stored network is gone without
// losing the way back. select_network disables the others for this session
// only; the stored conf on disk is untouched. emOS only: on Android the
// supplicant is Amazon's and networks go through the framework.
func JoinTransient(ssid []byte, psk string) error {
	if !onEmOS() {
		return errors.New("wifi: transient join is emOS only")
	}
	if err := validate(ssid, psk); err != nil {
		return err
	}
	out, err := wpaCli("add_network")
	if err != nil {
		return fmt.Errorf("wifi: add_network: %w", err)
	}
	id, ok := lastNetworkID(out)
	if !ok {
		return fmt.Errorf("wifi: add_network returned no id: %q", strings.TrimSpace(out))
	}

	steps := [][]string{{"set_network", id, "ssid", ssidSetValue(ssid)}}
	if psk == "" {
		steps = append(steps, []string{"set_network", id, "key_mgmt", "NONE"})
	} else {
		steps = append(steps,
			[]string{"set_network", id, "psk", pskSetValue(psk)},
			[]string{"set_network", id, "key_mgmt", "WPA-PSK"},
		)
	}
	steps = append(steps,
		[]string{"set_network", id, "scan_ssid", "1"}, // join even if the AP hides its name
		[]string{"enable_network", id},
		[]string{"select_network", id},
	)
	for _, s := range steps {
		out, err := wpaCli(s...)
		if err != nil {
			return fmt.Errorf("wifi: %s: %w", strings.Join(s, " "), err)
		}
		if strings.Contains(out, "FAIL") {
			return fmt.Errorf("wifi: %s: %s", strings.Join(s, " "), strings.TrimSpace(out))
		}
	}
	return nil
}
