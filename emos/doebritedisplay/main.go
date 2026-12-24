// doebritedisplay shows the time on the Echo Dot 3rd gen with clock
// (doebrite): four seven-segment digits behind the fabric, driven by one
// LP5036 on i2c. It takes the place of Amazon's displayd, which must be
// stopped first; two writers on the same frame file flicker.
//
// The device has no framebuffer. The kernel's lp5036 driver exposes two
// files in its sysfs directory, and this program writes only those:
//
//	frame       36 bytes as 72 hex digits, one per LED (see frame.go)
//	brightness  12 bytes as 24 hex digits, the chip's per-bank brightness
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"
)

const (
	driverName = "lp5036"
	alsName    = "tsl2572"
	alsAttr    = "in_illuminance0_input"

	// Stock holds every lit LED at 155 through its whole brightness range
	// and moves the chip's bank brightness from 5 to 255 (03K9's
	// led_display_config.json). Brighter than that it raises the level to
	// 206, which this program does not do.
	stockLevel    = 155
	minBrightness = 5
	maxBrightness = 255
)

// clock is the lp5036's sysfs directory.
type clock struct {
	dir string
}

// findByName returns the one directory under glob whose "name" file reads
// as name. Two matches is an error: nothing is opened by number.
func findByName(root, glob, name string) (string, error) {
	names, _ := filepath.Glob(filepath.Join(root, glob, "name"))
	var found []string
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err == nil && strings.TrimSpace(string(b)) == name {
			found = append(found, filepath.Dir(n))
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no %q under %s", name, filepath.Join(root, glob))
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%q is there %d times: %v", name, len(found), found)
}

func (c *clock) write(file, hexBytes string) error {
	return os.WriteFile(filepath.Join(c.dir, file), []byte(hexBytes), 0)
}

// show writes a frame. Always: on Fire OS init starts Amazon's displayd
// again behind our back, and it blanks the display as it comes up (03K9,
// 2026-12-24). A frame that was skipped as unchanged stayed dark.
func (c *clock) show(f Frame) error {
	return c.write("frame", hex.EncodeToString(f[:]))
}

// setBrightness sets all twelve banks alike. Always written, as the frame.
func (c *clock) setBrightness(b int) error {
	return c.write("brightness", strings.Repeat(fmt.Sprintf("%02x", b), 12))
}

// The other writer on Fire OS. Stopping it does not last: init starts it
// again with ledcontroller, so it is looked for on every tenth tick.
const (
	rivalService = "displayd"
	androidStop  = "/system/bin/stop"
	androidProp  = "/system/bin/getprop"
)

// stopRival stops displayd where Android's init runs it. On emOS neither
// tool exists and this does nothing.
func stopRival() {
	if _, err := os.Stat(androidStop); err != nil {
		return
	}
	out, err := exec.Command(androidProp, "init.svc."+rivalService).Output()
	if err != nil || strings.TrimSpace(string(out)) != "running" {
		return
	}
	if err := exec.Command(androidStop, rivalService).Run(); err != nil {
		log.Printf("stop %s: %v", rivalService, err)
		return
	}
	log.Printf("stopped %s, which writes the same display", rivalService)
}

// brightnessFor turns a percentage into the chip's bank brightness, on a
// curve the eye reads as even steps.
func brightnessFor(percent float64) int {
	p := math.Max(0, math.Min(100, percent)) / 100
	return minBrightness + int(math.Round(math.Pow(p, 2.2)*(maxBrightness-minBrightness)))
}

// percentForLux is the automatic brightness: the floor in a dark room, full
// from 300 lux, logarithmic between. Not Amazon's curve, which was not read.
func percentForLux(lux float64) float64 {
	const dark, bright = 1.0, 300.0
	if lux <= dark {
		return nightPercent
	}
	if lux >= bright {
		return 100
	}
	return nightPercent + (100-nightPercent)*math.Log(lux/dark)/math.Log(bright/dark)
}

// nightPercent is the automatic brightness in a dark room.
const nightPercent = 12

func readLux(dir string) (float64, error) {
	b, err := os.ReadFile(filepath.Join(dir, alsAttr))
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
}

func main() {
	var (
		root       = flag.String("root", "", "prefix for /sys, for a fixture")
		tz         = flag.String("tz", "Europe/Berlin", "time zone")
		twelve     = flag.Bool("12h", false, "twelve-hour clock")
		blink      = flag.Bool("blink", false, "blink the colon each second")
		brightness = flag.String("brightness", "auto", `"auto" (light sensor) or 0-100`)
		showText   = flag.String("show", "", "show up to four characters, e.g. \"12:34\" or \"HI\", and exit")
		walk       = flag.Bool("walk", false, "light each LED in turn, two seconds each, naming it")
		off        = flag.Bool("off", false, "blank the display and exit")
		printOnly  = flag.Bool("print", false, "draw as text on stdout instead of on the display")
	)
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("doebritedisplay: ")

	loc, err := time.LoadLocation(*tz)
	if err != nil {
		log.Fatalf("time zone: %v", err)
	}

	if *printOnly {
		face := TimeFace(time.Now().In(loc).Hour(), time.Now().In(loc).Minute(), *twelve)
		if *showText != "" {
			face = textFace(*showText)
		}
		f, err := Render(face, stockLevel)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s%s\n", Picture(f), hex.EncodeToString(f[:]))
		return
	}

	dir, err := findByName(*root, "/sys/bus/i2c/devices/*", driverName)
	if err != nil {
		log.Fatal(err)
	}
	c := &clock{dir: dir}
	log.Printf("clock at %s", dir)

	fixed := -1.0
	if *brightness != "auto" {
		if fixed, err = strconv.ParseFloat(*brightness, 64); err != nil || fixed < 0 || fixed > 100 {
			log.Fatalf("-brightness %q: want auto or 0-100", *brightness)
		}
	}
	alsDir := ""
	if fixed < 0 {
		if alsDir, err = findByName(*root, "/sys/bus/iio/devices/*", alsName); err != nil {
			log.Printf("light sensor: %v; staying at 40%%", err)
			fixed = 40
		}
	}
	start := fixed
	if start < 0 {
		start = 40
	}

	switch {
	case *off:
		must(c.show(Frame{}))
		return
	case *showText != "":
		f, err := Render(textFace(*showText), stockLevel)
		must(err)
		must(c.setBrightness(brightnessFor(start)))
		must(c.show(f))
		return
	case *walk:
		must(c.setBrightness(brightnessFor(start)))
		for i := 0; i < frameLEDs; i++ {
			var f Frame
			f[i] = stockLevel
			must(c.show(f))
			fmt.Printf("LED %2d  %s\n", i, ledName(i))
			time.Sleep(2 * time.Second)
		}
		must(c.show(Frame{}))
		return
	}

	// The clock. Dark on the way out, so a stopped service does not leave a
	// wrong time standing.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	percent := start
	for tick := 0; ; tick++ {
		if tick%10 == 0 {
			stopRival()
		}
		now := time.Now().In(loc)
		face := TimeFace(now.Hour(), now.Minute(), *twelve)
		if *blink && now.Second()%2 == 1 {
			face.Colon = false
		}
		if alsDir != "" {
			if lux, err := readLux(alsDir); err == nil {
				// A quarter of the way to the target each second: a hand
				// over the sensor does not make the clock jump.
				percent += (percentForLux(lux) - percent) / 4
			}
		}
		f, err := Render(face, stockLevel)
		if err == nil {
			err = c.setBrightness(brightnessFor(percent))
		}
		if err == nil {
			err = c.show(f)
		}
		if err != nil {
			log.Printf("%v", err)
		}
		// Wake just after the next second starts.
		wait := time.Second - time.Duration(now.Nanosecond()) + 5*time.Millisecond
		select {
		case <-stop:
			_ = c.show(Frame{})
			return
		case <-time.After(wait):
		}
	}
}

// textFace reads "12:34", "HI" and the like: a colon anywhere lights the
// colon and takes no digit.
func textFace(s string) Face {
	return Face{Text: strings.ReplaceAll(s, ":", ""), Colon: strings.Contains(s, ":")}
}

func ledName(i int) string {
	switch {
	case i == ledDotA, i == ledDotB:
		return "dot left of the digits"
	case i == ledColon, i == ledColon+1:
		return "colon"
	case i == ledTimer:
		return "timer indicator"
	case i == ledAlarm:
		return "alarm indicator"
	case i >= 34:
		return "not fitted"
	}
	for d, base := range digitBase {
		if i >= base && i < base+7 {
			return fmt.Sprintf("digit %d, segment %c", d+1, 'a'+i-base)
		}
	}
	return "?"
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
