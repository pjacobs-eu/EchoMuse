package rescue

import (
	"testing"
	"time"

	"github.com/wilbowes/EchoMuse/pkg/buttons"
)

const testHold = 10 * time.Second

// at is a readable clock: a base time plus a number of seconds.
func at(base time.Time, sec int) time.Time {
	return base.Add(time.Duration(sec) * time.Second)
}

func TestComboFiresOnceAfterTheFullHold(t *testing.T) {
	c := newCombo(testHold)
	t0 := time.Now()

	c.press(buttons.VolumeUpClick, t0)
	c.press(buttons.VolumeDownClick, t0)

	if c.fired(at(t0, 9)) {
		t.Fatal("fired before the hold elapsed")
	}
	if !c.fired(at(t0, 10)) {
		t.Fatal("did not fire at the hold")
	}
	if c.fired(at(t0, 20)) {
		t.Fatal("fired a second time for one gesture (latch failed)")
	}
}

func TestComboNeedsBothButtons(t *testing.T) {
	c := newCombo(testHold)
	t0 := time.Now()

	c.press(buttons.VolumeUpClick, t0)
	if c.fired(at(t0, 30)) {
		t.Fatal("fired with only one button held")
	}

	// A non-volume key never counts toward the pair.
	c.press(buttons.MuteClick, t0)
	c.press(buttons.DotClick, t0)
	if c.fired(at(t0, 30)) {
		t.Fatal("a non-volume key stood in for the second button")
	}
}

func TestComboReleaseBeforeHoldNeverFires(t *testing.T) {
	c := newCombo(testHold)
	t0 := time.Now()

	c.press(buttons.VolumeUpClick, t0)
	c.press(buttons.VolumeDownClick, t0)
	c.release(buttons.VolumeDownClick, at(t0, 5)) // let go early
	if c.fired(at(t0, 11)) {
		t.Fatal("fired after the pair was broken")
	}
}

func TestComboCountsFromTheLaterPress(t *testing.T) {
	c := newCombo(testHold)
	t0 := time.Now()

	c.press(buttons.VolumeUpClick, t0)
	c.press(buttons.VolumeDownClick, at(t0, 8)) // second button 8s later

	// 10s after the FIRST press is only 2s of both held: too early.
	if c.fired(at(t0, 10)) {
		t.Fatal("counted the hold from the first press, not the pair")
	}
	// 10s after the SECOND press completes the hold.
	if !c.fired(at(t0, 18)) {
		t.Fatal("did not fire a full hold after the pair was whole")
	}
}

func TestComboReArmsAfterRelease(t *testing.T) {
	c := newCombo(testHold)
	t0 := time.Now()

	c.press(buttons.VolumeUpClick, t0)
	c.press(buttons.VolumeDownClick, t0)
	if !c.fired(at(t0, 10)) {
		t.Fatal("first gesture did not fire")
	}

	// Let both go, then hold the pair again: rescue arms once more.
	c.release(buttons.VolumeUpClick, at(t0, 11))
	c.release(buttons.VolumeDownClick, at(t0, 11))
	c.press(buttons.VolumeUpClick, at(t0, 20))
	c.press(buttons.VolumeDownClick, at(t0, 20))
	if c.fired(at(t0, 29)) {
		t.Fatal("re-fired before the second hold elapsed")
	}
	if !c.fired(at(t0, 30)) {
		t.Fatal("did not re-arm for a second gesture")
	}
}
