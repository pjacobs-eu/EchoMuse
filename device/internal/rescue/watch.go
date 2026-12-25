package rescue

import (
	"context"
	"time"

	"github.com/wilbowes/EchoMuse/pkg/buttons"
)

// pollInterval is how often the watcher checks whether the hold has completed.
// The gesture produces no events while both buttons are simply held (evdev
// autorepeat is swallowed as neither a press nor a release), so completion is
// found by polling, not by an event.
const pollInterval = 200 * time.Millisecond

// Watcher couples the volume-button pair to a Mode: feed it volume events with
// OnVolume, and once the pair has been held together for RescueHold it enters
// rescue. Volume events arrive on one evdev goroutine; Run polls from its own,
// and the combo's lock covers the two.
type Watcher struct {
	combo *combo
	mode  *Mode
}

// NewWatcher watches for the rescue gesture and enters the given Mode when it
// completes.
func NewWatcher(mode *Mode) *Watcher {
	return &Watcher{combo: newCombo(RescueHold), mode: mode}
}

// OnVolume feeds one volume-button event to the gesture. The evdev reader calls
// it for every press and release of either volume key; non-volume codes are
// ignored by the combo. down is true for a press, false for a release.
func (w *Watcher) OnVolume(code buttons.ClickType, down bool, now time.Time) {
	if down {
		w.combo.press(code, now)
	} else {
		w.combo.release(code, now)
	}
}

// tick checks the hold at now and enters rescue if it has completed. It
// reports whether rescue was entered, for the test; Enter itself is
// once-only, so a later tick after entry is harmless.
func (w *Watcher) tick(now time.Time) bool {
	if w.combo.fired(now) {
		w.mode.Enter()
		return true
	}
	return false
}

// Run polls for the completed gesture until the context is cancelled. It keeps
// running after entering rescue: Enter is once-only, and the device leaves
// rescue by rebooting, not by this loop stopping.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(pollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			w.tick(now)
		}
	}
}
