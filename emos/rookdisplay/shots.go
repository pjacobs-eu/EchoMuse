package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"time"
)

// dumpScreens renders every screen with sample data to PNGs, with the round
// display's edge marked, so a layout can be checked without the device.
func dumpScreens(dir string, loc *time.Location) {
	u := newUI(loc)
	now := time.Date(2026, 12, 20, 22, 47, 0, 0, loc)
	nets := []network{
		{"Heimnetz", -48, "psk"}, {"FRITZ!Box 7590 XY", -61, "psk"},
		{"Gastnetz mit einem sehr langen Namen", -70, "open"},
		{"Firma", -72, "Enterprise"}, {"Nachbar", -80, "psk"},
		{"Nachbar 5G", -84, "WPA3"}, {"Drucker", -88, "psk"},
	}
	save := func(name string) {
		img := image.NewRGBA(image.Rect(0, 0, size, size))
		u.draw(img, now)
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				dx, dy := float64(x)-239.5, float64(y)-239.5
				if r2 := dx*dx + dy*dy; r2 > 240*240 {
					img.SetRGBA(x, y, color.RGBA{0x30, 0x30, 0x60, 0xff})
				}
			}
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			log.Fatal(err)
		}
	}
	save("1-home")
	u.screen, u.ssid, u.ip = scrSettings, "Heimnetz", "192.168.178.42"
	save("2-settings")
	u.screen, u.nets = scrWifi, nets
	save("3-wifi")
	u.scroll = 80
	save("4-wifi-scrolled")
	u.screen, u.target, u.scroll = scrKeyboard, nets[1], 0
	save("5-keyboard-empty")
	u.entry = []byte("Geheim!2026-ein-langes-Passwort")
	u.layer = 1
	save("6-keyboard-upper")
	u.layer = 2
	save("7-keyboard-symbols")
	u.layer = 3
	save("8-keyboard-symbols2")
	u.screen, u.msg, u.msgButton = scrMessage, []string{"Verbunden mit", "Heimnetz", "IP 192.168.178.42"}, "OK"
	save("9-message")
	u.screen, u.msg = scrConfirm, []string{"In TWRP neu starten?"}
	save("10-confirm")
}
