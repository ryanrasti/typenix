//go:build !noembed

package bundled

import (
	_ "embed"
	"os"
	"path/filepath"
	"sync"
)

//go:embed nixlibs/builtins.d.ts
var nixBuiltins string

//go:embed nixlibs/by-name.d.ts
var nixByName string

//go:embed nixlibs/nixpkgs.d.ts
var nixNixpkgs string

var NixLibContents = map[string]string{
	"builtins.d.ts": nixBuiltins,
	"by-name.d.ts":  nixByName,
	"nixpkgs.d.ts":  nixNixpkgs,
}

var NixLibNames = []string{"builtins.d.ts", "by-name.d.ts", "nixpkgs.d.ts"}

var resolvedNixLibPath string
var nixLibOnce sync.Once

// nixLibPath returns the path to nixlib type definitions.
// It checks for a nixlibs/ directory next to the executable first (real files,
// go-to-definition works in VS Code). Falls back to bundled:///nixlibs (embedded).
// nixLibPath returns the path to nixlib type definitions.
// Checks for a nixlibs/ directory next to the executable first (real files,
// so go-to-definition works in VS Code). Falls back to bundled:///nixlibs (embedded).
func nixLibPath() string {
	nixLibOnce.Do(func() {
		exe, err := os.Executable()
		if err == nil {
			// Resolve symlinks so we find nixlibs next to the real binary
			if realExe, err := filepath.EvalSymlinks(exe); err == nil {
				exe = realExe
			}
			dir := filepath.Join(filepath.Dir(exe), "nixlibs")
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				resolvedNixLibPath = dir
				return
			}
		}
		resolvedNixLibPath = "bundled:///nixlibs"
	})
	return resolvedNixLibPath
}
