package rescue

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wilbowes/EchoMuse/internal/config"
	"github.com/wilbowes/EchoMuse/internal/firewall"
)

// rescueRunDir is where the materialised dropbear, its host key and the
// symlink it is run through live: a tmpfs path, so a reboot discards them.
const rescueRunDir = "/run/rescue"

// listeningOn reports whether anything holds a listening TCP socket on the
// port, by reading /proc/net/tcp and tcp6 — the same source the firmware's SSH
// stat uses. A LISTEN socket is state 0A; the local port is the hex after the
// colon in the second field.
func listeningOn(port int) bool {
	want := fmt.Sprintf("%04X", port)
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 4 || f[3] != "0A" {
				continue
			}
			if i := strings.LastIndex(f[1], ":"); i >= 0 && f[1][i+1:] == want {
				return true
			}
		}
	}
	return false
}

// FreeUpPort22 clears init's key SSH off port 22 if it holds it, so the rescue
// dropbear can bind it. See freeUpPort22 for why removing init's enable flag,
// not killing tinysshd, is what frees the port.
func FreeUpPort22() error {
	return freeUpPort22(
		func() bool { return !listeningOn(RescueSSHPort) },
		func() error { _, err := config.WriteSSHEnabled(false); return err },
		time.Sleep,
		freeUpPoll, freeUpTimeout,
	)
}

// OpenSSH starts the rescue password SSH: dropbear (root / "rescue") on port
// 22. It frees 22 from init's key SSH if needed, writes the rescue root entry
// to /etc/passwd and removes any /etc/shadow that would shadow it (emOS's
// ramdisk has none, but a device that gained one would reject the password),
// materialises the embedded dropbear, makes a host key, opens the port in the
// firewall (emOS drops inbound, and init's own rule left with its listener),
// and starts dropbear supervised. All of it is on tmpfs or transient, so a
// reboot leaves no trace.
func OpenSSH() error {
	if len(dropbearBinary) < 4096 {
		return errors.New("rescue: no dropbear embedded in this build")
	}
	if err := FreeUpPort22(); err != nil {
		return err
	}

	_ = os.Remove("/etc/shadow")
	if err := os.WriteFile("/etc/passwd", []byte(rescuePasswdLine), 0o644); err != nil {
		return fmt.Errorf("rescue: write /etc/passwd: %w", err)
	}

	if err := os.MkdirAll(rescueRunDir, 0o755); err != nil {
		return fmt.Errorf("rescue: mkdir %s: %w", rescueRunDir, err)
	}
	bin := filepath.Join(rescueRunDir, "dropbearmulti")
	if err := os.WriteFile(bin, dropbearBinary, 0o755); err != nil {
		return fmt.Errorf("rescue: write dropbear: %w", err)
	}
	// dropbearmulti picks its program from argv[0]: run it as dropbearkey to
	// make the host key, then as dropbear to serve.
	keyTool := filepath.Join(rescueRunDir, "dropbearkey")
	_ = os.Remove(keyTool)
	if err := os.Symlink(bin, keyTool); err != nil {
		return fmt.Errorf("rescue: link dropbearkey: %w", err)
	}
	hostKey := filepath.Join(rescueRunDir, "hostkey")
	if out, err := exec.Command(keyTool, "-t", "ed25519", "-f", hostKey).CombinedOutput(); err != nil {
		return fmt.Errorf("rescue: dropbearkey: %w: %s", err, strings.TrimSpace(string(out)))
	}

	if err := firewall.Open(RescueSSHPort); err != nil {
		return fmt.Errorf("rescue: open port %d: %w", RescueSSHPort, err)
	}

	args := dropbearArgs(bin, hostKey, RescueSSHPort)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("rescue: start dropbear: %w", err)
	}
	go func() { _ = cmd.Wait() }() // reap; rescue ends at the next reboot
	return nil
}
