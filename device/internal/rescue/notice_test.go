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

func TestDecodeS16KeepsS16Units(t *testing.T) {
	// PlayCue mixes these values straight onto int16 PCM, so decoding must stay
	// in S16 units (±32768): normalising to [-1, 1) would be ~90dB too quiet.
	got := decodeS16(s16(0, 32767, -32768, 16384))
	want := []float64{0, 32767, -32768, 16384}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sample %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestDecodeS16DropsAnOddTrailingByte(t *testing.T) {
	if got := decodeS16([]byte{0x00, 0x40, 0x7f}); len(got) != 1 {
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
	out := Notice(48000)
	in := len(noticePCM) / 2
	if in == 0 {
		t.Fatal("embedded notice is empty")
	}
	if len(out) != in*3 {
		t.Fatalf("Notice(48000) = %d samples, want %d (3x the embedded %d)", len(out), in*3, in)
	}
	// S16 units, so every sample stays within the int16 range PlayCue mixes
	// onto; and it must not be the near-silent normalised signal the first cut
	// produced — at least one sample has real amplitude.
	peak := 0.0
	for _, s := range out {
		if s < -32768 || s > 32767 {
			t.Fatalf("sample %v out of int16 range", s)
		}
		a := s
		if a < 0 {
			a = -a
		}
		peak = max(peak, a)
	}
	if peak < 1 {
		t.Fatalf("notice peak %v — samples look normalised to [-1, 1), which is inaudible through PlayCue", peak)
	}
}
