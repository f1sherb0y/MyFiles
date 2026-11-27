//go:build !windows

package search

import (
	_ "embed"
	"encoding/binary"
)

// simplifiedPairs are the Traditional characters of the range with the
// Simplified form of each, as gen_simplified.go writes them from the
// Unicode Character Database.
//
//go:generate go run gen_simplified.go /usr/share/unicode/Unihan_Variants.txt.bz2
//go:embed simplified.bin
var simplifiedPairs []byte

// LicenseUnicode is the license of the Unicode Character Database, which
// the table of Simplified forms is made of.
//
//go:embed LICENSE-unicode
var LicenseUnicode string

// simplifiedTable is the Simplified form of every character of the
// range, where no system is asked for it: character for character, as
// Unicode's database has them, without the words that OpenCC would tell
// apart.
func simplifiedTable() []uint16 {
	t := make([]uint16, hanHigh-hanLow+1)
	for i := 0; i+4 <= len(simplifiedPairs); i += 4 {
		c, s := binary.LittleEndian.Uint16(simplifiedPairs[i:]), binary.LittleEndian.Uint16(simplifiedPairs[i+2:])
		if c >= hanLow && c <= hanHigh {
			// 0 for a character that is its own Simplified form.
			t[c-hanLow] = s
		}
	}
	return t
}
