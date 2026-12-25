package rescue

import (
	"errors"
	"testing"
	"time"

	"github.com/wilbowes/EchoMuse/pkg/buttons"
)

// fakeActions records the order of the side effects and can be made to fail a
// chosen step.
type fakeActions struct {
	order   []string
	failRed bool
	failWiFi bool
	failSSH bool
}

func (f *fakeActions) RedRing() error {
	f.order = append(f.order, "red")
	if f.failRed {
		return errors.New("no ring")
	}
	return nil
}
func (f *fakeActions) PlayNotice() error {
	f.order = append(f.order, "notice")
	return errors.New("no speaker") // always fails, to prove it never blocks
}
func (f *fakeActions) JoinRescueWiFi() error {
	f.order = append(f.order, "wifi")
	if f.failWiFi {
		return errors.New("no wifi")
	}
	return nil
}
func (f *fakeActions) OpenSSH() error {
	f.order = append(f.order, "ssh")
	if f.failSSH {
		return errors.New("no sshd")
	}
	return nil
}
func (f *fakeActions) ReportRescue() { f.order = append(f.order, "report") }

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestEnterRunsEveryStepInOrder(t *testing.T) {
	f := &fakeActions{}
	New(f, nil).Enter()

	want := []string{"red", "notice", "wifi", "ssh", "report"}
	if !equal(f.order, want) {
		t.Fatalf("order = %v, want %v", f.order, want)
	}
}

func TestEnterProceedsPastAFailedStep(t *testing.T) {
	// Every reachable-making step fails and the notice always fails; the whole
	// sequence must still be attempted, so a device in trouble gets every
	// chance at a way back.
	f := &fakeActions{failRed: true, failWiFi: true, failSSH: true}
	New(f, nil).Enter()

	want := []string{"red", "notice", "wifi", "ssh", "report"}
	if !equal(f.order, want) {
		t.Fatalf("a failed step stopped the sequence: order = %v, want %v", f.order, want)
	}
}

func TestEnterRunsOnlyOnce(t *testing.T) {
	f := &fakeActions{}
	m := New(f, nil)
	m.Enter()
	m.Enter()
	m.Enter()

	if got := len(f.order); got != 5 {
		t.Fatalf("entered more than once: %d side effects, want 5", got)
	}
}

func TestWatcherEntersOnlyAfterTheHold(t *testing.T) {
	f := &fakeActions{}
	w := NewWatcher(New(f, nil))
	t0 := time.Now()

	w.OnVolume(buttons.VolumeUpClick, true, t0)
	w.OnVolume(buttons.VolumeDownClick, true, t0)

	if w.tick(at(t0, 9)) {
		t.Fatal("entered before the hold elapsed")
	}
	if len(f.order) != 0 {
		t.Fatal("ran actions before the hold elapsed")
	}
	if !w.tick(at(t0, 10)) {
		t.Fatal("did not enter at the hold")
	}
	if len(f.order) != 5 {
		t.Fatalf("entry did not run the full sequence: %v", f.order)
	}
	// A later tick must not run the sequence again.
	w.tick(at(t0, 20))
	if len(f.order) != 5 {
		t.Fatalf("re-ran actions on a later tick: %v", f.order)
	}
}

func TestWatcherIgnoresALoneButton(t *testing.T) {
	f := &fakeActions{}
	w := NewWatcher(New(f, nil))
	t0 := time.Now()

	w.OnVolume(buttons.VolumeUpClick, true, t0)
	if w.tick(at(t0, 30)) {
		t.Fatal("entered with only one volume button held")
	}
}
