//go:build noembed

package bundled

import (
	"os"
	"path/filepath"
)

var NixLibNames = []string{"builtins.d.ts", "by-name.d.ts", "nixpkgs.d.ts"}
var NixLibContents map[string]string

func init() {
	dir := filepath.Join(bundledSourceDir(), "nixlibs")
	NixLibContents = make(map[string]string, len(NixLibNames))
	for _, name := range NixLibNames {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			panic("failed to read nixlib " + name + ": " + err.Error())
		}
		NixLibContents[name] = string(data)
	}
}
