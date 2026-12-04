// Command icongen draws Roost's canonical application icon.
//
// The geometry lives in internal/brand so the launcher icon and tray template
// cannot drift apart. Run `go run ./tools/icongen` after changing the mark.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/vst93/roost/internal/brand"
)

func main() {
	out := "icon.png"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	if dir := filepath.Dir(out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	f, err := os.Create(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	if err := brand.WriteAppIcon(f); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s (1024x1024)\n", out)
}
