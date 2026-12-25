//go:build arm64

package rescue

import _ "embed"

// dropbearBinary is the static aarch64 dropbearmulti, built from pinned source
// by dropbear/build-dropbear.sh. Produced into dropbear/ (gitignored); the
// firmware build runs the script first, a developer runs it once.
//
//go:embed dropbear/dropbearmulti-arm64
var dropbearBinary []byte
