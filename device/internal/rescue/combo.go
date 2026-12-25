// Package rescue is the hands-on recovery mode. Holding both volume buttons
// together for RescueHold puts the device onto a known rescue WiFi (SSID and
// password "rescue") with an open password SSH, paints the ring red, and plays
// a spoken notice. It exists for the device whose network has changed out from
// under it and whose out-of-band recovery (a USB cable) is gone: the gesture
// is physical, so it works when nothing else can reach the device, and it is
// transient — a reboot leaves rescue and restores the real network.
//
// The trigger lives here as a pure state machine so it can be exercised on the
// host (go test): the evdev reader feeds it the volume buttons' presses and
// releases with the event's time, and a driver polls fired(now).
package rescue

import (
	"sync"
	"time"

	"github.com/wilbowes/EchoMuse/pkg/buttons"
)

// RescueHold is how long both volume buttons must be held together to arm
// rescue. Long and deliberate on purpose: no ordinary volume press reaches it,
// and nobody triggers it by accident. The firmware's 7s action-button pairing
// hold is unrelated — a different button, and the action button is not on
// every board, which is why the volume pair is the gesture.
const RescueHold = 10 * time.Second

// combo tracks whether the two volume buttons are held together and fires once
// when they have been for the full hold. Both volume keys reach the firmware
// on one input device read by a single goroutine, so press/release never race
// each other; fired is polled from the driver goroutine, so a mutex guards the
// shared state.
type combo struct {
	mu        sync.Mutex
	hold      time.Duration
	upSince   time.Time // zero = the volume-up button is not held
	downSince time.Time // zero = the volume-down button is not held
	armed     bool      // fired for the current hold; cleared when one releases
}

func newCombo(hold time.Duration) *combo { return &combo{hold: hold} }

// press records a volume button going down; non-volume codes are ignored, and
// a repeated press without a release keeps the original down time.
func (c *combo) press(code buttons.ClickType, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch code {
	case buttons.VolumeUpClick:
		if c.upSince.IsZero() {
			c.upSince = now
		}
	case buttons.VolumeDownClick:
		if c.downSince.IsZero() {
			c.downSince = now
		}
	}
}

// release records a volume button going up. When the pair is no longer whole,
// the latch clears so a fresh hold can arm rescue again.
func (c *combo) release(code buttons.ClickType, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch code {
	case buttons.VolumeUpClick:
		c.upSince = time.Time{}
	case buttons.VolumeDownClick:
		c.downSince = time.Time{}
	}
	if c.upSince.IsZero() || c.downSince.IsZero() {
		c.armed = false
	}
}

// bothSince returns when the pair became held together, or the zero time if
// either is up. It is the LATER of the two down times: pressing one and then
// the other counts the hold from the second, so the full RescueHold is a
// deliberate hold of both, never the sum of two staggered presses. The caller
// holds the lock.
func (c *combo) bothSince() time.Time {
	if c.upSince.IsZero() || c.downSince.IsZero() {
		return time.Time{}
	}
	if c.upSince.After(c.downSince) {
		return c.upSince
	}
	return c.downSince
}

// fired reports whether the pair has now been held together for the full hold.
// It latches, so one gesture arms rescue exactly once however often it is
// polled; releasing either button (release) clears the latch.
func (c *combo) fired(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	since := c.bothSince()
	if since.IsZero() || c.armed {
		return false
	}
	if now.Sub(since) >= c.hold {
		c.armed = true
		return true
	}
	return false
}
