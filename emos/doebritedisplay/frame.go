package main

import "fmt"

// The clock is 34 single-colour LEDs behind one LP5036 (36 channels, two
// unused). The kernel driver takes a "frame" of 36 bytes, one per LED, in
// the order below; its device-tree channel-map turns that order into the
// chip's outputs, so nothing here knows the wiring.
//
// The order was read off 03K9's stock DisplayConfig.json and
// LEDSegmentConfig.json (Fire OS 6.5.7.4, NS65741, 2026-12-24):
//
//	0, 1    two dots left of the digits
//	2-8     digit 1, segments a b c d e f g
//	9-15    digit 2
//	16, 17  the colon
//	18-24   digit 3
//	25-31   digit 4
//	32      timer indicator
//	33      alarm indicator
const (
	frameLEDs = 36

	ledDotA  = 0
	ledDotB  = 1
	ledColon = 16 // and 17
	ledTimer = 32
	ledAlarm = 33
)

// digitBase is the first LED (segment a) of each of the four digits.
var digitBase = [4]int{2, 9, 18, 25}

// Segment bits: a is the top bar, then clockwise b c d e f, g the middle.
const (
	segA = 1 << iota
	segB
	segC
	segD
	segE
	segF
	segG
)

// glyphs is what a seven-segment digit can show. Lower case where the upper
// case form would read as a digit.
var glyphs = map[rune]byte{
	'0': segA | segB | segC | segD | segE | segF,
	'1': segB | segC,
	'2': segA | segB | segD | segE | segG,
	'3': segA | segB | segC | segD | segG,
	'4': segB | segC | segF | segG,
	'5': segA | segC | segD | segF | segG,
	'6': segA | segC | segD | segE | segF | segG,
	'7': segA | segB | segC,
	'8': segA | segB | segC | segD | segE | segF | segG,
	'9': segA | segB | segC | segD | segF | segG,
	'A': segA | segB | segC | segE | segF | segG,
	'b': segC | segD | segE | segF | segG,
	'C': segA | segD | segE | segF,
	'c': segD | segE | segG,
	'd': segB | segC | segD | segE | segG,
	'E': segA | segD | segE | segF | segG,
	'F': segA | segE | segF | segG,
	'H': segB | segC | segE | segF | segG,
	'h': segC | segE | segF | segG,
	'I': segE | segF,
	'J': segB | segC | segD | segE,
	'L': segD | segE | segF,
	'n': segC | segE | segG,
	'o': segC | segD | segE | segG,
	'P': segA | segB | segE | segF | segG,
	'r': segE | segG,
	'S': segA | segC | segD | segF | segG,
	't': segD | segE | segF | segG,
	'U': segB | segC | segD | segE | segF,
	'u': segC | segD | segE,
	'y': segB | segC | segD | segF | segG,
	'-': segG,
	'_': segD,
	' ': 0,
}

// A Frame is one picture: how bright each LED is, 0 to 255.
type Frame [frameLEDs]byte

// Face is what the clock shows, before it becomes LEDs.
type Face struct {
	Text  string // up to four characters, right-aligned
	Colon bool
	Timer bool
	Alarm bool
}

// Render lights the face's LEDs at the given level.
func Render(f Face, level byte) (Frame, error) {
	var out Frame
	chars := []rune(f.Text)
	if len(chars) > 4 {
		return out, fmt.Errorf("%q is longer than four characters", f.Text)
	}
	pad := 4 - len(chars)
	for i, c := range chars {
		g, ok := glyphs[c]
		if !ok {
			return out, fmt.Errorf("no seven-segment form for %q", c)
		}
		base := digitBase[pad+i]
		for s := 0; s < 7; s++ {
			if g&(1<<s) != 0 {
				out[base+s] = level
			}
		}
	}
	if f.Colon {
		out[ledColon], out[ledColon+1] = level, level
	}
	if f.Timer {
		out[ledTimer] = level
	}
	if f.Alarm {
		out[ledAlarm] = level
	}
	return out, nil
}

// TimeFace is hours and minutes. A leading zero on the hour is left dark, as
// on the stock clock.
func TimeFace(hour, minute int, twelve bool) Face {
	if twelve {
		hour %= 12
		if hour == 0 {
			hour = 12
		}
	}
	return Face{Text: fmt.Sprintf("%2d%02d", hour, minute), Colon: true}
}

// Picture draws a frame as text, for checking a layout without the device.
func Picture(f Frame) string {
	on := func(i int) bool { return f[i] != 0 }
	rows := [5][]byte{}
	for r := range rows {
		rows[r] = []byte("                             ")
	}
	put := func(r, c int, ch byte) { rows[r][c] = ch }
	col := [4]int{3, 9, 17, 23}
	for d, base := range digitBase {
		c := col[d]
		if on(base + 0) {
			put(0, c+1, '_')
			put(0, c+2, '_')
		}
		if on(base + 5) {
			put(1, c, '|')
			put(2, c, '|')
		}
		if on(base + 1) {
			put(1, c+3, '|')
			put(2, c+3, '|')
		}
		if on(base + 6) {
			put(2, c+1, '_')
			put(2, c+2, '_')
		}
		if on(base + 4) {
			put(3, c, '|')
			put(4, c, '|')
		}
		if on(base + 2) {
			put(3, c+3, '|')
			put(4, c+3, '|')
		}
		if on(base + 3) {
			put(4, c+1, '_')
			put(4, c+2, '_')
		}
	}
	if on(ledDotA) {
		put(1, 0, '.')
	}
	if on(ledDotB) {
		put(3, 0, '.')
	}
	if on(ledColon) {
		put(2, 14, '.')
	}
	if on(ledColon + 1) {
		put(4, 14, '.')
	}
	if on(ledTimer) {
		put(1, 28, 't')
	}
	if on(ledAlarm) {
		put(3, 28, 'a')
	}
	s := ""
	for _, r := range rows {
		s += string(r) + "\n"
	}
	return s
}
