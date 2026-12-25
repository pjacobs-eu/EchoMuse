package main

import (
	"context"
	"log"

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
	srv *server.Server
	spk *speaker.PcmSpeaker
	cc  *client.ControlClient
}

// RedRing paints the whole ring red and holds it: in rescue the device does
// nothing else, so nothing repaints over it.
func (a rescueActions) RedRing() error {
	a.srv.SetLEDs(allLEDs(255, 0, 0), nil)
	return nil
}

// PlayNotice speaks the rescue notice, best effort and off the entering
// goroutine: an 11-second clip must never hold up the WiFi and SSH steps.
func (a rescueActions) PlayNotice() error {
	spk := a.spk
	if spk == nil {
		return nil
	}
	go func() {
		defer func() { _ = recover() }()
		spk.PlayCue(rescue.Notice(speakerRate))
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
	srv *server.Server, spk *speaker.PcmSpeaker, cc *client.ControlClient) {
	mode := rescue.New(rescueActions{srv: srv, spk: spk, cc: cc}, log.Printf)
	w := rescue.NewWatcher(mode)
	bc.SetComboObserver(w.OnVolume)
	go w.Run(ctx)
}
