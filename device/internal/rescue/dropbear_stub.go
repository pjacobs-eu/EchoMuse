//go:build !arm && !arm64

package rescue

// dropbearBinary is empty off the device arches, so the package still builds
// and tests on the host. OpenSSH refuses to start when it is empty.
var dropbearBinary []byte
