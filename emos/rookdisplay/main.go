// rookdisplay draws the Echo Spot's round 480x480 display straight into the
// kernel framebuffer, with no Android: a clock, and a ring at the edge that
// shows what EchoMuse would show on an Echo Dot's 12-LED ring.
//
// EchoMuse writes each ring frame (12 LEDs, "rrggbb" hex each) to a file
// called "frame" in the ring driver's directory. This service creates that
// directory with "frame" as a FIFO and reads the frames from it.
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"image"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"
	"unsafe"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

const (
	size    = 480
	numLEDs = 12

	fbioGetVScreenInfo = 0x4600
	fbioPutVScreenInfo = 0x4601
	fbioGetFScreenInfo = 0x4602
	fbioPanDisplay     = 0x4606
)

// fb is the mapped framebuffer.
type fb struct {
	f                            *os.File
	vinfo                        [160]byte
	mem                          []byte
	stride                       int
	bytesPP                      int
	yresVirtual                  int
	rOff, gOff, bOff, aOff, aLen uint32
	page                         int
	warned                       bool
	shadow                       []byte
}

func u32(b []byte, off int) uint32       { return *(*uint32)(unsafe.Pointer(&b[off])) }
func putU32(b []byte, off int, v uint32) { *(*uint32)(unsafe.Pointer(&b[off])) = v }

func ioctl(fd uintptr, req uintptr, p unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(p)); e != 0 {
		return e
	}
	return nil
}

func openFB() (*fb, error) {
	var f *os.File
	var err error
	for _, p := range []string{"/dev/graphics/fb0", "/dev/fb0"} {
		if f, err = os.OpenFile(p, os.O_RDWR, 0); err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	d := &fb{f: f}
	if err := ioctl(f.Fd(), fbioGetVScreenInfo, unsafe.Pointer(&d.vinfo[0])); err != nil {
		return nil, fmt.Errorf("FBIOGET_VSCREENINFO: %w", err)
	}
	var fix [80]byte
	if err := ioctl(f.Fd(), fbioGetFScreenInfo, unsafe.Pointer(&fix[0])); err != nil {
		return nil, fmt.Errorf("FBIOGET_FSCREENINFO: %w", err)
	}
	v := d.vinfo[:]
	xres, yres := int(u32(v, 0)), int(u32(v, 4))
	d.yresVirtual = int(u32(v, 12))
	d.bytesPP = int(u32(v, 24)) / 8
	d.rOff, d.gOff, d.bOff = u32(v, 32), u32(v, 44), u32(v, 56)
	d.aOff, d.aLen = u32(v, 68), u32(v, 72)
	d.stride = int(u32(fix[:], 48))
	smem := int(u32(fix[:], 24))
	log.Printf("fb: %dx%d virtual %dx%d %dbpp stride %d smem %d r@%d g@%d b@%d a@%d/%d yoffset %d",
		xres, yres, u32(v, 8), d.yresVirtual, d.bytesPP*8, d.stride, smem,
		d.rOff, d.gOff, d.bOff, d.aOff, d.aLen, u32(v, 20))
	if xres != size || yres != size || d.bytesPP != 4 {
		return nil, fmt.Errorf("unexpected display %dx%d %d bytes/pixel", xres, yres, d.bytesPP)
	}
	need := d.stride * d.yresVirtual
	if smem < need {
		need = smem
	}
	d.mem, err = syscall.Mmap(int(f.Fd()), 0, need, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("mmap: %w", err)
	}
	return d, nil
}

// pack is one pixel in the framebuffer's format.
func (d *fb) pack(r, g, b uint32) uint32 {
	px := r<<d.rOff | g<<d.gOff | b<<d.bOff
	if d.aLen > 0 {
		px |= 0xff << d.aOff
	}
	return px
}

// load makes base the picture the next frames start from.
func (d *fb) load(base *image.RGBA) {
	if d.shadow == nil {
		d.shadow = make([]byte, size*size*4)
	}
	for i := 0; i < size*size; i++ {
		putU32(d.shadow, i*4, d.pack(uint32(base.Pix[i*4]), uint32(base.Pix[i*4+1]), uint32(base.Pix[i*4+2])))
	}
}

// set writes one pixel of the frame being drawn; off is 4*(y*size+x).
func (d *fb) set(off int, px uint32) { putU32(d.shadow, off, px) }

// present copies the frame to the page not on screen. The frame is drawn in
// ordinary memory first: the mapped framebuffer is uncached, and writing it a
// pixel at a time cost 250ns a pixel on the Spot.
func (d *fb) present() {
	if len(d.mem)/(d.stride*size) > 1 {
		d.page ^= 1
	}
	o := d.page * size * d.stride
	for y := 0; y < size; y++ {
		copy(d.mem[o+y*d.stride:], d.shadow[y*size*4:(y+1)*size*4])
	}
	d.flip()
}

// flip puts the page on screen.
func (d *fb) flip() {
	putU32(d.vinfo[:], 16, 0)                   // xoffset
	putU32(d.vinfo[:], 20, uint32(d.page*size)) // yoffset
	// FB_ACTIVATE_NOW. The driver ignores every flip while its no_update
	// flag is set, and only a mode set without FB_ACTIVATE_NO_UPDATE clears
	// it; the changed yoffset makes each call a mode set. (TWRP flips the
	// same way.)
	putU32(d.vinfo[:], 84, 0)
	if err := ioctl(d.f.Fd(), fbioPutVScreenInfo, unsafe.Pointer(&d.vinfo[0])); err != nil && !d.warned {
		d.warned = true
		log.Printf("fb: FBIOPUT_VSCREENINFO: %v", err)
	}
}

// ring holds what the 12 LEDs should show and what is on screen now.
type ring struct {
	mu     sync.Mutex
	target [numLEDs][3]float64
	cur    [numLEDs][3]float64
}

// readFrames reads EchoMuse's ring frames from the FIFO, forever.
func (r *ring) readFrames(path string, wake chan<- struct{}) {
	// O_RDWR: the FIFO then always has a reader and a writer, so a write
	// never blocks and a read never returns EOF when EchoMuse restarts.
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		log.Fatalf("ring: %v", err)
	}
	buf := make([]byte, 4096)
	for {
		n, err := f.Read(buf)
		if err != nil {
			log.Printf("ring: read: %v", err)
			time.Sleep(time.Second)
			continue
		}
		// Each write is one whole frame; with several queued, the last wins.
		if n < numLEDs*6 {
			continue
		}
		last := buf[n-n%(numLEDs*6)-numLEDs*6 : n-n%(numLEDs*6)]
		raw := make([]byte, numLEDs*3)
		if _, err := hex.Decode(raw, last); err != nil {
			continue
		}
		r.mu.Lock()
		for i := 0; i < numLEDs; i++ {
			for c := 0; c < 3; c++ {
				r.target[i][c] = float64(raw[i*3+c])
			}
		}
		r.mu.Unlock()
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// step eases what is shown toward the target; false once it has arrived.
func (r *ring) step() (out [numLEDs][3]float64, moving bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.cur {
		for c := 0; c < 3; c++ {
			d := r.target[i][c] - r.cur[i][c]
			if math.Abs(d) < 1 {
				r.cur[i][c] = r.target[i][c]
			} else {
				r.cur[i][c] += d * 0.45
				moving = true
			}
		}
	}
	return r.cur, moving
}

// ringPixel is one pixel of the ring band: the two LEDs it sits between, how
// far toward the second, and how bright the band is at its radius.
type ringPixel struct {
	off   int
	a, b  uint8
	t     int32 // 0..256
	alpha int32 // 0..256
}

func buildRing(led0Deg float64) []ringPixel {
	const (
		outer = 240.0
		core  = 228.0 // brightest radius
		inner = 190.0 // glow fades out here
	)
	var px []ringPixel
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-239.5, float64(y)-239.5
			rad := math.Hypot(dx, dy)
			if rad > outer || rad < inner {
				continue
			}
			var alpha float64
			if rad >= core {
				alpha = 1 - 0.25*(rad-core)/(outer-core)
			} else {
				g := (rad - inner) / (core - inner)
				alpha = g * g * g
			}
			// Degrees clockwise from 12 o'clock.
			deg := math.Atan2(dx, -dy) * 180 / math.Pi
			pos := math.Mod(deg-led0Deg+720, 360) / (360.0 / numLEDs)
			i := int(pos)
			t := pos - float64(i)
			t = t * t * (3 - 2*t) // smoothstep between neighbours
			px = append(px, ringPixel{
				off: (y*size + x) * 4, a: uint8(i % numLEDs), b: uint8((i + 1) % numLEDs),
				t: int32(t * 256), alpha: int32(alpha * 256),
			})
		}
	}
	return px
}

var (
	weekdays = []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	months   = []string{"", "Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
)

func mustFace(ttf []byte, pt float64) font.Face {
	f, err := opentype.Parse(ttf)
	if err != nil {
		log.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: pt, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		log.Fatal(err)
	}
	return face
}

func main() {
	ringDir := flag.String("ring", "/dev/emring", "directory to emulate the LED ring driver in")
	led0 := flag.Float64("led0", 0, "where LED 0 sits, degrees clockwise from 12 o'clock")
	tz := flag.String("tz", "Europe/Berlin", "time zone")
	once := flag.Bool("once", false, "draw one frame and exit")
	demo := flag.Bool("demo", false, "animate the ring without EchoMuse")
	shots := flag.String("shots", "", "render every screen to PNGs in this directory and exit")
	flag.Parse()
	log.SetFlags(log.Ltime)

	loc, err := time.LoadLocation(*tz)
	if err != nil {
		log.Fatalf("time zone: %v", err)
	}
	if *shots != "" {
		dumpScreens(*shots, loc)
		return
	}
	d, err := openFB()
	if err != nil {
		log.Fatalf("framebuffer: %v", err)
	}

	if err := os.MkdirAll(*ringDir, 0755); err != nil {
		log.Fatalf("ring: %v", err)
	}
	frame := filepath.Join(*ringDir, "frame")
	if st, err := os.Lstat(frame); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		_ = os.Remove(frame)
		if err := syscall.Mkfifo(frame, 0666); err != nil {
			log.Fatalf("ring: mkfifo: %v", err)
		}
	}
	log.Printf("ring: emulating the LED ring at %s", *ringDir)

	u := newUI(loc)
	touches := make(chan touchEvent, 64)
	watchTouch(touches)
	pixels := buildRing(*led0)
	base := image.NewRGBA(image.Rect(0, 0, size, size))

	r := &ring{}
	wake := make(chan struct{}, 1)
	go r.readFrames(frame, wake)

	if *demo {
		go func() {
			f, _ := os.OpenFile(frame, os.O_WRONLY, 0)
			for i := 0; ; i++ {
				var b []byte
				for l := 0; l < numLEDs; l++ {
					v := 40 + 215*math.Pow(0.5+0.5*math.Cos(2*math.Pi*(float64(l)/numLEDs-float64(i)/24)), 3)
					b = append(b, fmt.Sprintf("%02x%02x00", int(v), int(v*0.08))...)
				}
				f.Write(b)
				time.Sleep(60 * time.Millisecond)
			}
		}()
	}

	lastMinute := -1
	render := func() bool {
		now := time.Now().In(loc)
		if m := now.Hour()*60 + now.Minute(); m != lastMinute || u.dirty {
			lastMinute = m
			u.draw(base, now)
			d.load(base)
		}
		leds, moving := r.step()
		var li [numLEDs][3]int32
		for i := range leds {
			for c := 0; c < 3; c++ {
				li[i][c] = int32(leds[i][c])
			}
		}
		t1 := time.Now()
		for i := range pixels {
			p := &pixels[i]
			a, b := &li[p.a], &li[p.b]
			var rgb [3]uint32
			for c := 0; c < 3; c++ {
				v := (a[c]<<8 + (b[c]-a[c])*p.t) * p.alpha >> 16
				v += int32(base.Pix[p.off+c])
				if v > 255 {
					v = 255
				}
				rgb[c] = uint32(v)
			}
			d.set(p.off, d.pack(rgb[0], rgb[1], rgb[2]))
		}
		t2 := time.Now()
		d.present()
		if os.Getenv("ROOK_TIMING") != "" {
			log.Printf("prep %v draw %v flip %v", t1.Sub(now), t2.Sub(t1), time.Since(t2))
		}
		return moving
	}

	render()
	if *once {
		return
	}
	tick := time.NewTicker(33 * time.Millisecond)
	defer tick.Stop()
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	moving := false
	for {
		select {
		case <-wake:
			moving = true
		case e := <-touches:
			u.touch(e)
		case f := <-u.post:
			f()
		case <-clock.C:
			u.idle()
			if u.screen == scrSettings {
				u.refreshStatus()
			}
			if now := time.Now().In(loc); now.Hour()*60+now.Minute() != lastMinute {
				u.dirty = true
			}
		case <-tick.C:
			if moving {
				moving = render()
			}
		}
		if u.dirty && !moving {
			moving = render()
		}
	}
}
