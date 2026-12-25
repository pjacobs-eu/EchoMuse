package rescue

import (
	_ "embed"
	"encoding/binary"
)

// noticePCM is the spoken rescue notice, mono signed-16-bit little-endian PCM
// at NoticeRate. Embedded at 16kHz, not the speaker's 48kHz, to keep it to a
// third of the size in the firmware binary: it is speech, so the lower rate is
// inaudible against the saving, and upsample lifts it to the speaker's rate at
// play time. Regenerate with tools: ffmpeg -i rescue.mp3 -ar 16000 -ac 1 -f
// s16le assets/notice.pcm.
//
//go:embed assets/notice.pcm
var noticePCM []byte

// NoticeRate is the embedded notice's sample rate.
const NoticeRate = 16000

// decodeS16 turns signed-16-bit little-endian PCM into float64 samples in S16
// units (±32768), the form the speaker's PlayCue takes — it mixes the values
// straight onto int16 PCM, so a normalised [-1, 1) signal would be ~90dB too
// quiet and inaudible (the first cut did exactly that). A trailing odd byte
// (never expected) is dropped.
func decodeS16(pcm []byte) []float64 {
	n := len(pcm) / 2
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		s := int16(binary.LittleEndian.Uint16(pcm[2*i:]))
		out[i] = float64(s)
	}
	return out
}

// upsample lifts a signal by an integer factor with a zero-order hold —
// each sample repeated factor times. Crude, but a spoken rescue notice does
// not need a resampling filter, and it adds no dependency. factor <= 1 returns
// the input unchanged.
func upsample(in []float64, factor int) []float64 {
	if factor <= 1 {
		return in
	}
	out := make([]float64, 0, len(in)*factor)
	for _, s := range in {
		for j := 0; j < factor; j++ {
			out = append(out, s)
		}
	}
	return out
}

// Notice returns the embedded notice as float64 samples in S16 units at
// targetRate, ready for the speaker's PlayCue. targetRate should be a whole
// multiple of NoticeRate (48000/16000 = 3 on this speaker); a non-multiple
// falls to the integer factor, which only lowers the pitch slightly and never
// fails.
func Notice(targetRate int) []float64 {
	factor := targetRate / NoticeRate
	if factor < 1 {
		factor = 1
	}
	return upsample(decodeS16(noticePCM), factor)
}
