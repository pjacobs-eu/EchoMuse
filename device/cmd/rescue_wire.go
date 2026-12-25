package main

import (
	"context"
	"log"
	"sync/atomic"

	internalbuttons "github.com/wilbowes/EchoMuse/internal/bindings/buttons"
	"github.com/wilbowes/EchoMuse/internal/bindings/speaker"
	"github.com/wilbowes/EchoMuse/internal/client"
	"github.com/wilbowes/EchoMuse/internal/rescue"
	"github.com/wilbowes/EchoMuse/internal/server"
)

// rescueActions wires rescue.Actions to this running device. The reachable-
// making steps that need no device objects live in the rescue package
// (OpenSSH, JoinRescueWiFi); here are the three that touch the ring, the
// speaker and the control link.
type rescueActions struct {
	srv    *server.Server
	spk    *speaker.PcmSpeaker
	cc     *client.ControlClient
	active *atomic.Bool
}

// RedRing paints the whole ring red and holds it: in rescue the device does
// nothing else, so nothing repaints over it. It also raises the active flag
// the volume buttons read, so the release that ends the two-button hold is
// already inert by the time it arrives — RedRing runs first in the sequence,
// which makes it the right place to say "rescue owns the device from here".
func (a rescueActions) RedRing() error {
	if a.active != nil {
		a.active.Store(true)
	}
	a.srv.SetLEDs(allLEDs(255, 0, 0), nil)
	return nil
}

// PlayNotice speaks the rescue notice, best effort and off the entering
// goroutine: an 11-second clip must never hold up the WiFi and SSH steps.
//
// The notice is mixed through PlayCue, which sits AFTER the software volume, so
// it carries the device's current volume gain itself — otherwise it would play
// at full scale whatever the volume is set to. Notice returns a fresh slice, so
// scaling it in place is safe.
func (a rescueActions) PlayNotice() error {
	spk := a.spk
	if spk == nil {
		return nil
	}
	samples := rescue.Notice(speakerRate)
	if gain := speaker.VolumeGain(a.srv.VolumeLevel()); gain < 1 {
		for i := range samples {
			samples[i] *= gain
		}
	}
	go func() {
		defer func() { _ = recover() }()
		spk.PlayCue(samples)
	}()
	return nil
}

func (a rescueActions) JoinRescueWiFi() error { return rescue.JoinRescueWiFi() }

func (a rescueActions) OpenSSH() error { return rescue.OpenSSH() }

// ReportRescue tells the controller the device is in rescue. First cut: a log
// line the controller collects on the next connect. The ESPHome-satellite
// suppression and a dashboard "Rescue" state come next, controller-side.
func (a rescueActions) ReportRescue() {
	a.cc.SendLog("warn", `[rescue] active: WiFi "rescue", SSH root password "rescue"; reboot to leave`)
}

// startRescue arms the rescue gesture for this process: both volume buttons
// held for rescue.RescueHold enter rescue mode. SetComboObserver must run
// before SubscribeToButton, so this is called ahead of it.
func startRescue(ctx context.Context, bc *internalbuttons.EvDevController,
	srv *server.Server, spk *speaker.PcmSpeaker, cc *client.ControlClient,
	active *atomic.Bool) {
	mode := rescue.New(rescueActions{srv: srv, spk: spk, cc: cc, active: active}, log.Printf)
	w := rescue.NewWatcher(mode)
	bc.SetComboObserver(w.OnVolume)
	go w.Run(ctx)
}
