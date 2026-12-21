package main

import (
	"encoding/binary"
	"log"
	"os"
	"path/filepath"
	"unsafe"
)

// touchEvent is one finger event in screen pixels.
type touchEvent struct {
	kind int // touchDown, touchMove, touchUp
	x, y int
}

const (
	touchDown = iota
	touchMove
	touchUp

	evSyn, evKey, evAbs  = 0, 1, 3
	absMTPosX, absMTPosY = 0x35, 0x36
	absMTTrackingID      = 0x39
	btnTouch             = 0x14a
)

// absRange reads an axis's maximum, 0 when the device does not have it.
func absRange(f *os.File, axis int) int {
	var info [6]int32 // value, min, max, fuzz, flat, resolution
	// EVIOCGABS(axis) = _IOR('E', 0x40+axis, struct input_absinfo)
	req := uintptr(0x80184540 + axis)
	if err := ioctl(f.Fd(), req, unsafe.Pointer(&info[0])); err != nil {
		return 0
	}
	return int(info[2])
}

// watchTouch opens every input device that reports multi-touch positions and
// sends its events, scaled to the screen, forever.
func watchTouch(out chan<- touchEvent) {
	paths, _ := filepath.Glob("/dev/input/event*")
	n := 0
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		maxX, maxY := absRange(f, absMTPosX), absRange(f, absMTPosY)
		if maxX <= 0 || maxY <= 0 {
			f.Close()
			continue
		}
		n++
		log.Printf("touch: %s (0..%d, 0..%d)", p, maxX, maxY)
		go readTouch(f, maxX, maxY, out)
	}
	if n == 0 {
		log.Printf("touch: no multi-touch input device found")
	}
}

func readTouch(f *os.File, maxX, maxY int, out chan<- touchEvent) {
	// struct input_event on a 64-bit kernel: 16 bytes of time, then type,
	// code and value. A 32-bit userspace would see 8 bytes of time.
	const evSize = 24
	buf := make([]byte, evSize*32)
	x, y := 0, 0
	down, wasDown, moved := false, false, false
	for {
		n, err := f.Read(buf)
		if err != nil {
			log.Printf("touch: %v", err)
			return
		}
		for o := 0; o+evSize <= n; o += evSize {
			typ := binary.LittleEndian.Uint16(buf[o+16:])
			code := binary.LittleEndian.Uint16(buf[o+18:])
			val := int(int32(binary.LittleEndian.Uint32(buf[o+20:])))
			switch {
			case typ == evAbs && code == absMTPosX:
				x, moved = val*(size-1)/maxX, true
			case typ == evAbs && code == absMTPosY:
				y, moved = val*(size-1)/maxY, true
			case typ == evAbs && code == absMTTrackingID:
				down = val >= 0
			case typ == evKey && code == btnTouch:
				down = val != 0
			case typ == evSyn && code == 0:
				switch {
				case down && !wasDown:
					out <- touchEvent{touchDown, x, y}
				case down && moved:
					out <- touchEvent{touchMove, x, y}
				case !down && wasDown:
					out <- touchEvent{touchUp, x, y}
				}
				wasDown, moved = down, false
			}
		}
	}
}
