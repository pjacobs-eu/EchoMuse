package rescue

import (
	"errors"
	"strconv"
	"time"
)

// Rescue SSH credentials. Known and weak BY DESIGN: entering rescue takes a
// deliberate physical gesture and the mode is transient (a reboot leaves it),
// so a published password is the point, not a leak. The trade-off — anyone on
// the known "rescue" network during an ACTIVE rescue session can log in — is
// recorded in docs/history/device.md.
const (
	RescueUser     = "root"
	RescuePassword = "rescue"
	// RescueSSHPort is where the rescue dropbear listens: port 22, so a plain
	// `ssh root@<ip>` reaches it. freeUpPort22 clears init's key SSH off 22
	// first when it holds it.
	RescueSSHPort = 22
	// freeUpPoll and freeUpTimeout bound the wait for init to release 22 after
	// its enable flag is removed; init's ssh_main re-checks every SSH_POLL_S
	// (2s), so a 3s wait covers one poll with margin.
	freeUpPoll    = 200 * time.Millisecond
	freeUpTimeout = 4 * time.Second
)

// rescuePasswdLine is the /etc/passwd entry the rescue SSH authenticates
// against: root with a baked SHA-512 crypt of RescuePassword under a fixed
// salt, so the firmware needs no crypt() at runtime. emOS's root filesystem is
// a ramdisk, so this file is tmpfs and a reboot discards it. The login shell is
// the console's.
const rescuePasswdLine = "root:$6$emosRescue$2eJGQZK13WADh2YKSWmTnMwRdOXWtPbcudEeH6DfDqW4irSOKHHsROU6Z/DVHeqeX33Ti4PiAwFYdWu6xBwgS/:0:0:root:/:/system/bin/sh\n"

// freeUpPort22 ensures init's key SSH (tinysshd) is not holding port 22, so
// the rescue dropbear can bind it. init itself is the listener on 22 — it forks
// tinysshd per connection — so killing a tinysshd process would not free the
// port; the listener is released only when init stops wanting SSH. disableInit
// does exactly that by removing init's enable flag, and init closes the socket
// within a couple of seconds (ssh_main polls every SSH_POLL_S). When 22 is
// already free (the default, key SSH off) nothing is touched.
//
// The removed flag is a persistent change on /data, restored by the
// controller's config push on the next normal connect; the one edge case (key
// SSH stays off if the device never reconnects after rescue) is in
// docs/history/device.md.
func freeUpPort22(free func() bool, disableInit func() error, sleep func(time.Duration), poll, timeout time.Duration) error {
	if free() {
		return nil
	}
	if err := disableInit(); err != nil {
		return err
	}
	for waited := time.Duration(0); waited < timeout; waited += poll {
		sleep(poll)
		if free() {
			return nil
		}
	}
	return errors.New("rescue: port 22 still held after disabling init SSH")
}

// dropbearArgs is the rescue dropbear command line. Password auth is dropbear's
// default, so -s (which would disable it) is deliberately absent; root login
// and a non-blank root password are allowed by default. -F keeps it in the
// foreground so the firmware supervises it, -E logs to stderr, -p binds the
// port, and -r names the host key the firmware generated into tmpfs. The exact
// flags are confirmed on hardware when the embedded dropbear first runs on a
// device.
func dropbearArgs(binPath, hostKeyPath string, port int) []string {
	return []string{
		binPath,
		"-F",
		"-E",
		"-p", strconv.Itoa(port),
		"-r", hostKeyPath,
	}
}
