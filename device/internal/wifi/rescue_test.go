package wifi

import "testing"

func TestSSIDSetValueQuotesPlainAndHexesControl(t *testing.T) {
	if got := ssidSetValue([]byte("rescue")); got != `"rescue"` {
		t.Errorf("ssidSetValue(rescue) = %q, want %q", got, `"rescue"`)
	}
	// A control byte cannot be quoted in the conf, so it goes hex.
	if got := ssidSetValue([]byte{'a', 0x01, 'b'}); got != "610162" {
		t.Errorf("ssidSetValue(control) = %q, want hex 610162", got)
	}
}

func TestSSIDLineBuildsOnTheValue(t *testing.T) {
	// The conf line and the wpa_cli value must stay one rule.
	if ssidLine([]byte("rescue")) != "\tssid="+ssidSetValue([]byte("rescue")) {
		t.Error("ssidLine diverged from ssidSetValue")
	}
}

func TestPSKSetValue(t *testing.T) {
	if got := pskSetValue("rescue"); got != `"rescue"` {
		t.Errorf("pskSetValue(rescue) = %q, want %q", got, `"rescue"`)
	}
	hexPSK := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789ABCDEF"
	if got := pskSetValue(hexPSK); got != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" {
		t.Errorf("pskSetValue(64-hex) = %q, want bare lowercase", got)
	}
}

func TestLastNetworkID(t *testing.T) {
	cases := []struct {
		out  string
		id   string
		okay bool
	}{
		{"0\n", "0", true},
		{"Selected interface 'wlan0'\n3\n", "3", true}, // banner then id
		{"12", "12", true},
		{"FAIL\n", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		id, ok := lastNetworkID(c.out)
		if ok != c.okay || id != c.id {
			t.Errorf("lastNetworkID(%q) = (%q, %v), want (%q, %v)", c.out, id, ok, c.id, c.okay)
		}
	}
}
