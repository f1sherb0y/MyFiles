// Command idxbench measures the index of file names: how long reading a
// volume takes, how large the index is, and how long searches take.
//
//	idxbench -root /mnt/data [-save dir] [-scope /mnt/data/Code] [-n 20] query...
//
// With -load it maps an index a run with -save wrote instead of reading
// the volume.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"myfiles/internal/index"
	"myfiles/internal/search"
)

func main() {
	root := flag.String("root", "/", "the volume or folder to index")
	save := flag.String("save", "", "a folder to write the index to")
	load := flag.Bool("load", false, "map the index written to -save, not read the volume")
	scope := flag.String("scope", "", "a folder to search in")
	rounds := flag.Int("n", 15, "how often each query runs")
	limit := flag.Int("limit", 1000, "the most results kept")
	show := flag.Int("show", 3, "how many results to print")
	workers := flag.Int("workers", 0, "how many folders are read at once, 0 for as many as suits the machine")
	hidden := flag.Bool("hidden", false, "show hidden files")
	all := flag.Bool("all", false, "read what the rules of a first run leave unread too")
	cold := flag.Bool("rest", false, "give the index's memory back before each search, as after a while without one")
	flag.Parse()

	rules := index.NewRules(index.DefaultRules(), os.ExpandEnv)
	var ix *index.Index
	store := index.Store{Dir: *save}
	key := "bench-" + strings.Trim(strings.ReplaceAll(*root, "/", "-"), "-")
	start := time.Now()
	if *load {
		var err error
		if ix, err = store.Load(key); err != nil {
			fmt.Println("load:", err)
			os.Exit(1)
		}
		fmt.Printf("mapped %d rows in %v\n", ix.Len(), time.Since(start).Round(time.Microsecond))
	} else {
		sc := index.NewScratch(*save)
		var seen atomic.Int64
		opts := index.WalkOptions{Scratch: sc, Workers: *workers, Progress: &seen}
		if !*all {
			opts.Skip = rules.Unread(*root)
		}
		scans, rootID, err := index.Walk(context.Background(), *root, opts)
		if err != nil {
			fmt.Println("read:", err)
			os.Exit(1)
		}
		read := time.Since(start)
		n := seen.Load()
		fmt.Printf("read %d files in %v (%.0f files/s)\n", n, read.Round(time.Millisecond), float64(n)/read.Seconds())
		start = time.Now()
		rootSep := strings.TrimRight(*root, "/") + "/"
		if *save != "" {
			ix, err = store.Build(key, rootSep, rootID, scans, false, index.Meta{}, sc)
			if err != nil {
				fmt.Println("build:", err)
				os.Exit(1)
			}
		} else {
			ix = index.Build(rootSep, rootID, scans, false)
		}
		sc.Close()
		fmt.Printf("built %d rows in %v\n", ix.Len(), time.Since(start).Round(time.Millisecond))
		if *save != "" {
			if files, _ := filepath.Glob(filepath.Join(*save, key+".*.idx")); len(files) > 0 {
				if info, err := os.Stat(files[len(files)-1]); err == nil {
					fmt.Printf("the index is %.1f MB, %.1f bytes a file\n", float64(info.Size())/(1<<20), float64(info.Size())/float64(ix.Len()))
				}
			}
		}
	}
	start = time.Now()
	v := index.NewView(ix, rules)
	fmt.Printf("marked by the rules in %v\n", time.Since(start).Round(time.Millisecond))
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("the program's own memory: %.1f MB\n", float64(ms.HeapInuse)/(1<<20))

	for _, text := range flag.Args() {
		q := search.ParseQuery(text, search.DefaultOptions(), ':', nil)
		req := &index.Request{Query: q, Scope: *scope, Limit: *limit, ShowHidden: *hidden}
		var took []time.Duration
		var res []index.Result
		total := 0
		for round := range *rounds {
			if *cold {
				ix.Rest()
			}
			// Another search each time: one asked again is answered from
			// what the last found.
			req.Limit = *limit + round
			start := time.Now()
			res, total = v.Search(context.Background(), req)
			took = append(took, time.Since(start))
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		fmt.Printf("%-24q %8d matches  median %-10v best %-10v worst %v\n", text, total,
			took[len(took)/2].Round(time.Microsecond), took[0].Round(time.Microsecond), took[len(took)-1].Round(time.Microsecond))
		for i := 0; i < len(res) && i < *show; i++ {
			fmt.Println("    ", res[i].Path)
		}
	}
}
