package main

import (
	"encoding/hex"
	"strings"
	"testing"
)

// The frame for 12:34 at level 0x9b, written to 03K9 by hand on 2026-12-24
// before this program existed.
func TestTimeFrameMatchesTheOneWrittenByHand(t *testing.T) {
	f, err := Render(TimeFace(12, 34, false), 0x9b)
	if err != nil {
		t.Fatal(err)
	}
	want := "0000009b9b000000009b9b009b9b009b9b9b9b9b9b9b00009b009b9b00009b9b00000000"
	if got := hex.EncodeToString(f[:]); got != want {
		t.Errorf("12:34\n got %s\nwant %s", got, want)
	}
}

func TestLeadingZeroOfTheHourIsDark(t *testing.T) {
	f, _ := Render(TimeFace(7, 5, false), 1)
	for i := 2; i <= 8; i++ {
		if f[i] != 0 {
			t.Errorf("LED %d lit for 7:05", i)
		}
	}
}

func TestTwelveHourClock(t *testing.T) {
	for _, c := range []struct {
		h    int
		want string
	}{{0, "1200"}, {12, "1200"}, {13, " 100"}, {23, "1100"}} {
		if got := TimeFace(c.h, 0, true).Text; got != c.want {
			t.Errorf("hour %d: %q, want %q", c.h, got, c.want)
		}
	}
}

func TestEveryLEDBelongsToOnePart(t *testing.T) {
	f, _ := Render(Face{Text: "8888", Colon: true, Timer: true, Alarm: true}, 1)
	lit := 0
	for _, v := range f {
		lit += int(v)
	}
	// 28 segments, the colon's two, timer and alarm; the left dots and the
	// two spare channels stay dark.
	if lit != 32 {
		t.Errorf("%d LEDs lit, want 32", lit)
	}
	if f[ledDotA] != 0 || f[ledDotB] != 0 || f[34] != 0 || f[35] != 0 {
		t.Error("a dot or a spare channel is lit")
	}
}

func TestRenderRefusesWhatItCannotShow(t *testing.T) {
	if _, err := Render(Face{Text: "12345"}, 1); err == nil {
		t.Error("five characters accepted")
	}
	if _, err := Render(Face{Text: "W"}, 1); err == nil {
		t.Error("W accepted")
	}
}

func TestPictureOfEight(t *testing.T) {
	f, _ := Render(Face{Text: "8"}, 1)
	p := Picture(f)
	if strings.Count(p, "|") != 8 || strings.Count(p, "_") != 6 {
		t.Errorf("picture of 8:\n%s", p)
	}
}
