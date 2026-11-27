//go:build !linux

package index

// keepCaches is for Linux, where what the kernel keeps of the files a
// program asks about counts as the program's memory (see cache_linux.go).
func keepCaches() (done func()) { return func() {} }
