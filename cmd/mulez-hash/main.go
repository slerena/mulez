// Command mulez-hash computes eD2k hashes and prints ed2k:// links.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	ed2khash "mulez/internal/hash"
	"mulez/internal/link"
)

func main() {
	linkOnly := flag.Bool("link-only", false, "print only the ed2k:// link")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: %s [-link-only] <file>...\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}

	exit := 0
	for _, path := range flag.Args() {
		if err := run(path, *linkOnly); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			exit = 1
		}
	}
	os.Exit(exit)
}

func run(path string, linkOnly bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	h, parts, err := ed2khash.File(f, uint64(info.Size()))
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("empty files are not valid eD2k transfers")
	}
	l := link.FileLink{
		Name:       link.SanitizeName(filepath.Base(path)),
		Size:       uint64(info.Size()),
		Hash:       h,
		PartHashes: ed2khash.Set(parts),
	}
	if linkOnly {
		fmt.Println(l.String())
		return nil
	}
	fmt.Printf("%s  %s\n", h, path)
	fmt.Println(l.String())
	return nil
}
