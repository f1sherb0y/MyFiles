//go:build ignore

// Command gen_simplified writes simplified.bin: the Simplified form of
// each Traditional character of the range the search folds, from the
// Unicode Character Database's Unihan_Variants.txt (kSimplifiedVariant).
//
//	go run gen_simplified.go /usr/share/unicode/Unihan_Variants.txt.bz2
//
// The file is pairs of 16-bit numbers, the low byte first: a character,
// and its Simplified form. A character that is one of its own Simplified
// forms, or has none in the range, is left as it is.
package main

import (
	"bufio"
	"compress/bzip2"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

const hanLow, hanHigh = 0x3400, 0x9FFF

func main() {
	f, err := os.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(os.Args[1], ".bz2") {
		r = bzip2.NewReader(f)
	}
	point := func(s string) int {
		s, _, _ = strings.Cut(s, "<")
		v, err := strconv.ParseInt(strings.TrimPrefix(s, "U+"), 16, 32)
		if err != nil {
			panic(s)
		}
		return int(v)
	}
	to := map[int]int{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != 3 || f[1] != "kSimplifiedVariant" {
			continue
		}
		c := point(f[0])
		if c < hanLow || c > hanHigh {
			continue
		}
		forms := strings.Fields(f[2])
		first, own := 0, false
		for _, form := range forms {
			s := point(form)
			if s == c {
				own = true
			} else if first == 0 && s >= hanLow && s <= hanHigh {
				first = s
			}
		}
		if !own && first != 0 {
			to[c] = first
		}
	}
	// A form that is folded further itself is followed to its end, for
	// two names that fold to the same to compare the same.
	for c, s := range to {
		for n := 0; n < 4; n++ {
			next, ok := to[s]
			if !ok || next == c {
				break
			}
			s = next
		}
		to[c] = s
	}
	keys := make([]int, 0, len(to))
	for c := range to {
		keys = append(keys, c)
	}
	sort.Ints(keys)
	out := make([]byte, 0, 4*len(keys))
	for _, c := range keys {
		out = binary.LittleEndian.AppendUint16(out, uint16(c))
		out = binary.LittleEndian.AppendUint16(out, uint16(to[c]))
	}
	if err := os.WriteFile("simplified.bin", out, 0o644); err != nil {
		panic(err)
	}
	fmt.Println(len(keys), "characters")
}
