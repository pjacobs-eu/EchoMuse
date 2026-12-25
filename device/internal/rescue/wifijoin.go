package rescue

import "github.com/wilbowes/EchoMuse/internal/wifi"

// RescueSSID is the network rescue joins. Known and fixed, like the password:
// the point is that a plain phone hotspot named "rescue" with password
// "rescue" reaches a stranded device with nothing to configure.
const RescueSSID = "rescue"

// JoinRescueWiFi joins the rescue network transiently (wifi.JoinTransient does
// not touch the stored conf, so a reboot returns to the real network).
func JoinRescueWiFi() error {
	return wifi.JoinTransient([]byte(RescueSSID), RescuePassword)
}
