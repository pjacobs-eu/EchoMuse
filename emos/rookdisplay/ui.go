package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"
)

const (
	scrHome = iota
	scrSettings
	scrWifi
	scrKeyboard
	scrMessage
	scrConfirm
)

var (
	colBG      = color.RGBA{0, 0, 0, 0xff}
	colText    = color.RGBA{0xf2, 0xf2, 0xf2, 0xff}
	colDim     = color.RGBA{0x9a, 0x9a, 0x9a, 0xff}
	colButton  = color.RGBA{0x24, 0x24, 0x26, 0xff}
	colKey     = color.RGBA{0x2c, 0x2c, 0x30, 0xff}
	colKeyFn   = color.RGBA{0x1a, 0x1a, 0x1c, 0xff}
	colPressed = color.RGBA{0x8c, 0x1e, 0x14, 0xff}
	colAccent  = color.RGBA{0xe0, 0x30, 0x1e, 0xff}
)

// button is a rectangle that does something when tapped.
type button struct {
	r      image.Rectangle
	label  string
	bg     color.RGBA
	face   font.Face
	fg     color.RGBA
	left   bool // label left-aligned instead of centred
	note   string
	action func()
}

type ui struct {
	screen int
	dirty  bool
	loc    *time.Location
	// post runs a function on the main loop; background work reports through it.
	post chan func()

	big, title, text, small, key font.Face

	// touch
	isDown       bool
	downX, downY int
	lastY        int
	downAt       time.Time
	dragged      bool
	pressed      int // index into buttons, -1 for none
	buttons      []button
	lastTouch    time.Time
	scrollAtDown int

	// settings
	ssid, ip string

	// wifi list
	nets     []network
	scanning bool
	scanErr  string
	scroll   int
	scanGen  int

	// keyboard
	target network
	entry  []byte
	layer  int
	hint   string

	// message / confirm
	msg       []string
	msgButton string
	msgNext   func()
	confirmDo func()
}

func newUI(loc *time.Location) *ui {
	return &ui{
		loc: loc, dirty: true, pressed: -1, post: make(chan func(), 16),
		big:   mustFace(gobold.TTF, 128),
		title: mustFace(gobold.TTF, 26),
		text:  mustFace(goregular.TTF, 22),
		small: mustFace(goregular.TTF, 18),
		key:   mustFace(goregular.TTF, 24),
	}
}

func (u *ui) show(screen int) {
	u.screen, u.dirty, u.pressed = screen, true, -1
}

// ── drawing ────────────────────────────────────────────────────────────────

func textWidth(face font.Face, s string) int {
	return (&font.Drawer{Face: face}).MeasureString(s).Round()
}

func drawText(img *image.RGBA, face font.Face, s string, x, baseline int, c color.Color) {
	d := &font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face,
		Dot: fixed.P(x, baseline)}
	d.DrawString(s)
}

func drawTextCentred(img *image.RGBA, face font.Face, s string, cx, baseline int, c color.Color) {
	drawText(img, face, s, cx-textWidth(face, s)/2, baseline, c)
}

// fit shortens s with an ellipsis until it is no wider than w.
func fit(face font.Face, s string, w int) string {
	if textWidth(face, s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 && textWidth(face, string(r)+"…") > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// fitTail keeps the END of s: what was typed last is what must be visible.
func fitTail(face font.Face, s string, w int) string {
	if textWidth(face, s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 && textWidth(face, "…"+string(r)) > w {
		r = r[1:]
	}
	return "…" + string(r)
}

func (u *ui) drawButton(img *image.RGBA, i int) {
	b := u.buttons[i]
	bg := b.bg
	if i == u.pressed && b.action != nil {
		bg = colPressed
	}
	draw.Draw(img, b.r, image.NewUniform(bg), image.Point{}, draw.Src)
	base := b.r.Min.Y + b.r.Dy()/2 + 8
	if b.left {
		w := b.r.Dx() - 20
		if b.note != "" {
			nw := textWidth(u.small, b.note)
			drawText(img, u.small, b.note, b.r.Max.X-10-nw, base-1, colDim)
			w -= nw + 10
		}
		drawText(img, b.face, fit(b.face, b.label, w), b.r.Min.X+10, base, b.fg)
		return
	}
	drawTextCentred(img, b.face, fit(b.face, b.label, b.r.Dx()-8), b.r.Min.X+b.r.Dx()/2, base, b.fg)
}

func (u *ui) add(r image.Rectangle, label string, action func()) *button {
	u.buttons = append(u.buttons, button{r: r, label: label, bg: colButton,
		face: u.text, fg: colText, action: action})
	return &u.buttons[len(u.buttons)-1]
}

// draw lays the current screen out and paints it. The layout is rebuilt each
// time, so the buttons a touch is tested against are the ones on screen.
func (u *ui) draw(img *image.RGBA, now time.Time) {
	u.buttons = u.buttons[:0]
	draw.Draw(img, img.Bounds(), image.NewUniform(colBG), image.Point{}, draw.Src)
	switch u.screen {
	case scrHome:
		drawTextCentred(img, u.big, now.Format("15:04"), size/2, 278, colText)
		date := fmt.Sprintf("%s, %d. %s", weekdays[now.Weekday()], now.Day(), months[now.Month()])
		drawTextCentred(img, u.text, date, size/2, 330, colDim)
	case scrSettings:
		u.layoutSettings(img)
	case scrWifi:
		u.layoutWifi(img)
	case scrKeyboard:
		u.layoutKeyboard(img)
	case scrMessage, scrConfirm:
		u.layoutMessage(img)
	}
	if u.screen != scrWifi { // the list draws its own, clipped
		for i := range u.buttons {
			u.drawButton(img, i)
		}
	}
	u.dirty = false
}

// ── settings ───────────────────────────────────────────────────────────────

func (u *ui) openSettings() {
	u.show(scrSettings)
	u.refreshStatus()
}

func (u *ui) refreshStatus() {
	go func() {
		ssid, ip := wifiStatus()
		u.post <- func() {
			if ssid != u.ssid || ip != u.ip {
				u.ssid, u.ip = ssid, ip
				if u.screen == scrSettings {
					u.dirty = true
				}
			}
		}
	}()
}

func (u *ui) layoutSettings(img *image.RGBA) {
	drawTextCentred(img, u.title, "Einstellungen", size/2, 78, colText)
	status := "kein Netz"
	if u.ip != "" {
		status = "IP " + u.ip
	}
	drawTextCentred(img, u.small, status, size/2, 104, colDim)

	const x0, x1, h, gap = 70, 410, 46, 6
	y := 120
	row := func() image.Rectangle {
		r := image.Rect(x0, y, x1, y+h)
		y += h + gap
		return r
	}
	wl := "WLAN: nicht verbunden"
	if u.ssid != "" {
		wl = "WLAN: " + u.ssid
	}
	u.add(row(), wl, u.openWifi)

	br := row()
	cur, max := brightness()
	u.add(image.Rect(br.Min.X, br.Min.Y, br.Min.X+80, br.Max.Y), "−", func() { u.stepBrightness(-1) })
	u.add(image.Rect(br.Min.X+86, br.Min.Y, br.Max.X-86, br.Max.Y),
		fmt.Sprintf("Helligkeit %d%%", (cur*100+max/2)/max), nil).bg = colBG
	u.add(image.Rect(br.Max.X-80, br.Min.Y, br.Max.X, br.Max.Y), "+", func() { u.stepBrightness(1) })

	u.add(row(), "Neustart", func() {
		u.confirm([]string{"Spot neu starten?"}, func() { restart(false) })
	})
	u.add(row(), "Recovery (TWRP)", func() {
		u.confirm([]string{"In TWRP neu starten?"}, func() { restart(true) })
	})
	u.add(row(), "Zurück", func() { u.show(scrHome) })
}

const backlight = "/sys/class/leds/lcd-backlight/"

func readInt(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func brightness() (cur, max int) {
	cur, max = readInt(backlight+"brightness"), readInt(backlight+"max_brightness")
	if max <= 0 {
		max = 255
	}
	return
}

func (u *ui) stepBrightness(dir int) {
	cur, max := brightness()
	cur += dir * max / 8
	if cur < max/16 { // never dark: the way back is on this screen
		cur = max / 16
	}
	if cur > max {
		cur = max
	}
	_ = os.WriteFile(backlight+"brightness", []byte(strconv.Itoa(cur)), 0644)
	u.dirty = true
}

// restart reboots; with recovery, into TWRP. The bootloader boots the recovery
// partition when the MISC partition starts with "boot-recovery" (confirmed on
// this device, 2026-12-20), and TWRP clears it again.
func restart(recovery bool) {
	if recovery {
		bcb := make([]byte, 2048)
		copy(bcb, "boot-recovery")
		copy(bcb[64:], "recovery\n")
		for _, p := range []string{"/dev/block/mmcblk0p8", "/dev/mmcblk0p8"} {
			if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
				_, _ = f.Write(bcb)
				_ = f.Sync()
				f.Close()
				break
			}
		}
	}
	syscall.Sync()
	time.Sleep(300 * time.Millisecond)
	_ = syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART)
}

// ── messages ───────────────────────────────────────────────────────────────

func (u *ui) message(lines []string, button string, next func()) {
	u.msg, u.msgButton, u.msgNext = lines, button, next
	u.show(scrMessage)
}

func (u *ui) confirm(lines []string, do func()) {
	u.msg, u.confirmDo = lines, do
	u.show(scrConfirm)
}

func (u *ui) layoutMessage(img *image.RGBA) {
	y := 210 - 15*len(u.msg)
	for _, l := range u.msg {
		drawTextCentred(img, u.text, fit(u.text, l, 380), size/2, y, colText)
		y += 32
	}
	if u.screen == scrConfirm {
		u.add(image.Rect(110, 290, 230, 340), "Ja", func() {
			u.message([]string{"Einen Moment …"}, "", nil)
			do := u.confirmDo
			go func() { time.Sleep(400 * time.Millisecond); do() }()
		}).bg = colPressed
		u.add(image.Rect(250, 290, 370, 340), "Nein", u.openSettings)
		return
	}
	if u.msgButton != "" {
		u.add(image.Rect(160, 300, 320, 350), u.msgButton, u.msgNext)
	}
}

// ── wifi list ──────────────────────────────────────────────────────────────

const (
	listTop, listBottom = 90, 352
	rowH                = 52
)

func (u *ui) openWifi() {
	u.show(scrWifi)
	u.scroll = 0
	u.scanGen++
	gen := u.scanGen
	u.scanning = true
	go func() {
		for i := 0; ; i++ {
			nets, err := scanNetworks()
			if i == 0 && err == nil {
				// The first results are the previous scan's; give this one time.
				time.Sleep(4 * time.Second)
				nets, err = scanNetworks()
			}
			stop := false
			done := make(chan struct{})
			u.post <- func() {
				defer close(done)
				if u.scanGen != gen || u.screen != scrWifi {
					stop = true
					return
				}
				u.scanning = false
				if err != nil {
					u.scanErr = "WLAN nicht bereit"
				} else {
					u.scanErr = ""
					u.nets = nets
				}
				if !u.isDown {
					u.dirty = true
				}
			}
			<-done
			if stop {
				return
			}
			time.Sleep(8 * time.Second)
		}
	}()
}

func (u *ui) layoutWifi(img *image.RGBA) {
	// The rows first, then the header and footer over whatever a scrolled row
	// leaves outside the list.
	max := len(u.nets)*rowH - (listBottom - listTop)
	if max < 0 {
		max = 0
	}
	if u.scroll > max {
		u.scroll = max
	}
	if u.scroll < 0 {
		u.scroll = 0
	}
	for i, n := range u.nets {
		n := n
		y := listTop + i*rowH - u.scroll
		if y+rowH <= listTop || y >= listBottom {
			continue
		}
		b := u.add(image.Rect(75, y+3, 405, y+rowH-3), n.ssid, nil)
		b.left = true
		switch n.security {
		case "psk":
			b.note = signalNote(n.signal)
			b.action = func() { u.openKeyboard(n) }
		case "open":
			b.note = "offen " + signalNote(n.signal)
			b.action = func() { u.join(n, "") }
		default:
			b.note, b.fg = n.security, colDim
		}
		// Only what is inside the list can be touched.
		b.r = b.r.Intersect(image.Rect(0, listTop, size, listBottom))
		u.drawButton(img, len(u.buttons)-1)
	}
	draw.Draw(img, image.Rect(0, 0, size, listTop), image.NewUniform(colBG), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, listBottom, size, size), image.NewUniform(colBG), image.Point{}, draw.Src)
	drawTextCentred(img, u.title, "WLAN", size/2, 70, colText)
	switch {
	case u.scanErr != "":
		drawTextCentred(img, u.text, u.scanErr, size/2, 230, colDim)
	case len(u.nets) == 0:
		drawTextCentred(img, u.text, "Suche Netze …", size/2, 230, colDim)
	}
	u.add(image.Rect(150, 362, 330, 408), "Zurück", u.openSettings)
	u.drawButton(img, len(u.buttons)-1)
}

func signalNote(dbm int) string {
	switch {
	case dbm >= -55:
		return "●●●●"
	case dbm >= -67:
		return "●●●○"
	case dbm >= -78:
		return "●●○○"
	}
	return "●○○○"
}

// ── keyboard ───────────────────────────────────────────────────────────────

var keyLayers = [4][3]string{
	{"qwertzuiop", "asdfghjkl", "yxcvbnm"},
	{"QWERTZUIOP", "ASDFGHJKL", "YXCVBNM"},
	{"1234567890", "@#$%&-+()/", "*\"':;!?"},
	{"~`|^{}[]<>", "\\_=.,$%&+-", "!?*\"'/@"},
}

func (u *ui) openKeyboard(n network) {
	u.target, u.entry, u.layer, u.hint = n, nil, 0, ""
	u.show(scrKeyboard)
}

func (u *ui) typeKey(c byte) {
	if len(u.entry) < 64 {
		u.entry = append(u.entry, c)
	}
	if u.layer == 1 {
		u.layer = 0
	}
	u.hint, u.dirty = "", true
}

func (u *ui) layoutKeyboard(img *image.RGBA) {
	field := image.Rect(111, 56, 369, 100)
	draw.Draw(img, field, image.NewUniform(colKeyFn), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(field.Min.X, field.Max.Y-2, field.Max.X, field.Max.Y),
		image.NewUniform(colAccent), image.Point{}, draw.Src)
	switch {
	case u.hint != "":
		drawTextCentred(img, u.small, u.hint, size/2, 85, colAccent)
	case len(u.entry) == 0:
		drawTextCentred(img, u.small, fit(u.small, "Passwort: "+u.target.ssid, 240), size/2, 85, colDim)
	default:
		drawText(img, u.text, fitTail(u.text, string(u.entry), 238), field.Min.X+10, 86, colText)
	}

	rows := keyLayers[u.layer]
	keyRow := func(keys string, y, w int, pre, post *button) {
		n := len(keys)
		total := n * w
		if pre != nil {
			total += pre.r.Dx()
		}
		if post != nil {
			total += post.r.Dx()
		}
		x := (size - total) / 2
		place := func(b *button) {
			b.r = image.Rect(x+2, y+2, x+b.r.Dx()-2, y+56)
			x += b.r.Dx() + 4
			u.buttons = append(u.buttons, *b)
		}
		if pre != nil {
			place(pre)
		}
		for i := 0; i < n; i++ {
			c := keys[i]
			place(&button{r: image.Rect(0, 0, w, 0), label: string(c), bg: colKey,
				face: u.key, fg: colText, action: func() { u.typeKey(c) }})
		}
		if post != nil {
			place(post)
		}
	}
	fn := func(w int, label string, action func()) *button {
		return &button{r: image.Rect(0, 0, w, 0), label: label, bg: colKeyFn,
			face: u.text, fg: colText, action: action}
	}
	keyRow(rows[0], 128, 41, nil, nil)
	keyRow(rows[1], 186, 44, nil, nil)
	shiftLabel, shiftTo := "↑", 1
	switch u.layer {
	case 1:
		shiftTo = 0
	case 2:
		shiftLabel, shiftTo = "=\\<", 3
	case 3:
		shiftLabel, shiftTo = "123", 2
	}
	keyRow(rows[2], 244, 44,
		fn(48, shiftLabel, func() { u.layer, u.dirty = shiftTo, true }),
		fn(48, "←", func() {
			if len(u.entry) > 0 {
				u.entry = u.entry[:len(u.entry)-1]
			}
			u.hint, u.dirty = "", true
		}))

	modeLabel, modeTo := "?123", 2
	if u.layer >= 2 {
		modeLabel, modeTo = "abc", 0
	}
	x := (size - 380) / 2
	bottom := func(w int, b *button) {
		b.r = image.Rect(x+2, 304, x+w-2, 358)
		x += w
		u.buttons = append(u.buttons, *b)
	}
	bottom(80, fn(0, modeLabel, func() { u.layer, u.dirty = modeTo, true }))
	bottom(40, &button{label: ",", bg: colKey, face: u.key, fg: colText, action: func() { u.typeKey(',') }})
	bottom(140, &button{label: "Leer", bg: colKey, face: u.small, fg: colDim, action: func() { u.typeKey(' ') }})
	bottom(40, &button{label: ".", bg: colKey, face: u.key, fg: colText, action: func() { u.typeKey('.') }})
	ok := fn(0, "OK", func() {
		if !validPSK(string(u.entry)) {
			u.hint, u.dirty = "8–63 Zeichen nötig", true
			return
		}
		u.join(u.target, string(u.entry))
	})
	ok.bg = colPressed
	bottom(80, ok)
	u.add(image.Rect(160, 366, 320, 410), "Abbrechen", u.openWifi)
}

// join sets the network and waits to see the device get an address.
func (u *ui) join(n network, psk string) {
	u.entry = nil
	u.message([]string{"Verbinde mit", n.ssid, "…"}, "", nil)
	go func() {
		if err := joinNetwork(n, psk); err != nil {
			u.post <- func() {
				u.message([]string{"Konnte WLAN nicht setzen", err.Error()}, "OK", u.openWifi)
			}
			return
		}
		for i := 0; i < 40; i++ {
			time.Sleep(2 * time.Second)
			ssid, ip := wifiStatus()
			if ssid == n.ssid && ip != "" {
				u.post <- func() {
					u.ssid, u.ip = ssid, ip
					u.message([]string{"Verbunden mit", ssid, "IP " + ip}, "OK", u.openSettings)
				}
				return
			}
		}
		u.post <- func() {
			u.message([]string{"Keine Verbindung", "Passwort prüfen"}, "OK", u.openWifi)
		}
	}()
}

// ── touch ──────────────────────────────────────────────────────────────────

func (u *ui) hit(x, y int) int {
	p := image.Pt(x, y)
	for i := len(u.buttons) - 1; i >= 0; i-- {
		if u.buttons[i].action != nil && p.In(u.buttons[i].r) {
			return i
		}
	}
	return -1
}

func (u *ui) touch(e touchEvent) {
	u.lastTouch = time.Now()
	switch e.kind {
	case touchDown:
		u.isDown, u.dragged = true, false
		u.downX, u.downY, u.lastY, u.downAt = e.x, e.y, e.y, time.Now()
		u.scrollAtDown = u.scroll
		if p := u.hit(e.x, e.y); p != u.pressed {
			u.pressed, u.dirty = p, true
		}
	case touchMove:
		if !u.isDown {
			return
		}
		u.lastY = e.y
		if abs(e.x-u.downX) > 14 || abs(e.y-u.downY) > 14 {
			if !u.dragged && u.pressed >= 0 {
				u.pressed, u.dirty = -1, true
			}
			u.dragged = true
		}
		if u.dragged && u.screen == scrWifi {
			if s := u.scrollAtDown - (e.y - u.downY); s != u.scroll {
				u.scroll, u.dirty = s, true
			}
		}
	case touchUp:
		if !u.isDown {
			return
		}
		u.isDown = false
		pressed := u.pressed
		if pressed >= 0 {
			u.pressed, u.dirty = -1, true
		}
		if u.screen == scrHome {
			// Swipe down from the upper half, or hold: open the settings.
			swipe := u.downY < 220 && u.lastY-u.downY > 90
			hold := !u.dragged && time.Since(u.downAt) > 700*time.Millisecond
			if swipe || hold {
				u.openSettings()
			}
			return
		}
		if !u.dragged && pressed >= 0 && pressed < len(u.buttons) {
			if a := u.buttons[pressed].action; a != nil {
				a()
			}
		}
	}
}

// idle returns to the clock from a screen nobody is using.
func (u *ui) idle() {
	if u.screen == scrHome || u.screen == scrMessage || u.isDown {
		return
	}
	if time.Since(u.lastTouch) > 90*time.Second {
		u.scanGen++
		u.entry = nil
		u.show(scrHome)
	}
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}
