//go:build arm

package rescue

import _ "embed"

// dropbearBinary is the static armv7 dropbearmulti, built from pinned source by
// dropbear/build-dropbear.sh. See dropbear_arm64.go.
//
//go:embed dropbear/dropbearmulti-arm
var dropbearBinary []byte
