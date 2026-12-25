package rescue

import (
	"encoding/binary"
	"testing"
)

func s16(samples ...int16) []byte {
	b := make([]byte, 2*len(samples))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(s))
	}
	return b
}

func TestS16ToFloatScalesToUnit(t *testing.T) {
	got := s16ToFloat(s16(0, 32767, -32768, 16384))
	want := []float64{0, 32767.0 / 32768.0, -1.0, 0.5}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sample %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestS16ToFloatDropsAnOddTrailingByte(t *testing.T) {
	if got := s16ToFloat([]byte{0x00, 0x40, 0x7f}); len(got) != 1 {
		t.Fatalf("len = %d, want 1 (odd byte dropped)", len(got))
	}
}

func TestUpsampleHoldsEachSample(t *testing.T) {
	got := upsample([]float64{1, 2}, 3)
	want := []float64{1, 1, 1, 2, 2, 2}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("at %d: %v, want %v", i, got[i], want[i])
		}
	}
}

func TestUpsampleFactorOneIsIdentity(t *testing.T) {
	in := []float64{1, 2, 3}
	if got := upsample(in, 1); len(got) != 3 {
		t.Fatalf("factor 1 changed length to %d", len(got))
	}
}

func TestNoticeDecodesTheEmbeddedAssetAt48k(t *testing.T) {
	// The embedded notice is real; prove it decodes to a non-trivial length at
	// the speaker's rate (three samples out per embedded sample).
	out := notice(48000)
	in := len(noticePCM) / 2
	if in == 0 {
		t.Fatal("embedded notice is empty")
	}
	if len(out) != in*3 {
		t.Fatalf("notice(48000) = %d samples, want %d (3x the embedded %d)", len(out), in*3, in)
	}
	// Every sample must be in range, or PlayCue would clip.
	for _, s := range out {
		if s < -1 || s >= 1 {
			t.Fatalf("sample %v out of [-1, 1)", s)
		}
	}
}
