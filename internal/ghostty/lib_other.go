//go:build !(windows && amd64) && !(linux && (amd64 || arm64))

package ghostty

// The program carries no library here.
var library []byte

const name = ""
