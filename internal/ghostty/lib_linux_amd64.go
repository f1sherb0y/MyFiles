package ghostty

import _ "embed"

// library is the build of libghostty-vt for this system, and name what the
// plugin calls it.
//
//go:embed libghostty-vt-linux-amd64.so
var library []byte

const name = "libghostty-vt.so"
