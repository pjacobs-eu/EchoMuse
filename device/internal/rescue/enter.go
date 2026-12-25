package rescue

import "sync"

// Actions are the side effects entering rescue performs. Each is its own seam
// so the sequence is tested with fakes, and so a board or platform can swap one
// implementation without the order here changing.
type Actions interface {
	// RedRing paints the ring solid red and holds it: rescue owns the ring
	// until the next reboot. This is the guaranteed confirmation that the
	// gesture registered, so it comes first and does not depend on audio.
	RedRing() error

	// PlayNotice speaks the rescue notice once. BEST EFFORT: audio needs the
	// speaker path up, and a device deep enough in trouble to need rescue may
	// not have it. A failure here never holds up the parts that make the
	// device reachable.
	PlayNotice() error

	// JoinRescueWiFi joins the rescue network transiently, leaving the stored
	// configuration untouched, so a reboot returns to the real network.
	JoinRescueWiFi() error

	// OpenSSH starts the rescue password SSH (dropbear, root / "rescue"). It
	// takes port 22 when free; when init's key SSH holds 22 it frees it first
	// (see sshd.go).
	OpenSSH() error

	// ReportRescue tells the controller the device is in rescue, so it stays
	// visible and fixable in the dashboard but is withheld from Home Assistant
	// as a voice satellite.
	ReportRescue()
}

// Mode runs the rescue sequence exactly once per process: a reboot is how
// rescue is left, so a second trigger within one boot is a no-op.
type Mode struct {
	actions Actions
	logf    func(format string, args ...any)
	once    sync.Once
}

// New makes a Mode. logf may be nil.
func New(a Actions, logf func(format string, args ...any)) *Mode {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Mode{actions: a, logf: logf}
}

// Enter performs the rescue sequence. The reachable-making steps (ring, WiFi,
// SSH) each run even if an earlier one failed — a device in rescue is a device
// in trouble, and one broken step must not strand the rest. The spoken notice
// is best effort and never blocks them.
func (m *Mode) Enter() {
	m.once.Do(func() {
		m.logf("[rescue] entering: both volume buttons held")

		if err := m.actions.RedRing(); err != nil {
			m.logf("[rescue] red ring failed: %v", err)
		}
		if err := m.actions.PlayNotice(); err != nil {
			m.logf("[rescue] notice not played (best effort): %v", err)
		}
		if err := m.actions.JoinRescueWiFi(); err != nil {
			m.logf("[rescue] rescue WiFi join failed: %v", err)
		}
		if err := m.actions.OpenSSH(); err != nil {
			m.logf("[rescue] rescue SSH failed: %v", err)
		}
		m.actions.ReportRescue()

		m.logf("[rescue] active: WiFi \"rescue\", SSH root/\"rescue\"; reboot to leave")
	})
}
