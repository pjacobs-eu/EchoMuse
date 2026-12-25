package rescue

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestFreeUpPort22DoesNothingWhenFree(t *testing.T) {
	disabled := false
	err := freeUpPort22(
		func() bool { return true },                 // already free
		func() error { disabled = true; return nil }, // must not be called
		func(time.Duration) {},
		freeUpPoll, freeUpTimeout,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if disabled {
		t.Fatal("disabled init SSH when port 22 was already free")
	}
}

func TestFreeUpPort22DisablesInitThenWaits(t *testing.T) {
	// 22 is held until the third free() check (after disable + two polls).
	checks := 0
	free := func() bool {
		checks++
		return checks >= 3
	}
	disabled, slept := 0, 0
	err := freeUpPort22(
		free,
		func() error { disabled++; return nil },
		func(time.Duration) { slept++ },
		freeUpPoll, freeUpTimeout,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if disabled != 1 {
		t.Fatalf("disableInit called %d times, want 1", disabled)
	}
	if slept == 0 {
		t.Fatal("did not wait for init to release the port")
	}
}

func TestFreeUpPort22GivesUpIfNeverFree(t *testing.T) {
	err := freeUpPort22(
		func() bool { return false }, // never frees
		func() error { return nil },
		func(time.Duration) {},
		freeUpPoll, freeUpTimeout,
	)
	if err == nil {
		t.Fatal("expected an error when port 22 never frees")
	}
}

func TestFreeUpPort22ReturnsDisableError(t *testing.T) {
	boom := errors.New("cannot remove flag")
	err := freeUpPort22(
		func() bool { return false },
		func() error { return boom },
		func(time.Duration) { t.Fatal("waited after disable failed") },
		freeUpPoll, freeUpTimeout,
	)
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the disable error", err)
	}
}

func TestDropbearArgsKeepPasswordAuth(t *testing.T) {
	args := dropbearArgs("/run/rescue/dropbear", "/run/rescue/hostkey", RescueSSHPort)
	joined := strings.Join(args, " ")
	for _, flag := range []string{"-s", "-w", "-g"} {
		if strings.Contains(joined, " "+flag) || args[0] == flag {
			t.Fatalf("args contain %q, which would block root password login: %v", flag, args)
		}
	}
	if !strings.Contains(joined, "-p 22") {
		t.Fatalf("args do not bind port 22: %v", args)
	}
	if args[0] != "/run/rescue/dropbear" {
		t.Fatalf("argv[0] = %q, want the binary path", args[0])
	}
}

func TestRescuePasswdLineShape(t *testing.T) {
	if !strings.HasPrefix(rescuePasswdLine, "root:$6$") {
		t.Fatal("passwd line is not a root SHA-512 crypt entry")
	}
	if !strings.HasSuffix(rescuePasswdLine, "\n") {
		t.Fatal("passwd line must end with a newline")
	}
	fields := strings.Split(strings.TrimRight(rescuePasswdLine, "\n"), ":")
	if len(fields) != 7 {
		t.Fatalf("passwd line has %d fields, want 7: %q", len(fields), rescuePasswdLine)
	}
}
