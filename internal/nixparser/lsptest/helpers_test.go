package lsptest

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// readBuiltinsDTS reads the builtins.d.ts from the nixpkgs submodule.
func readBuiltinsDTS(t *testing.T) string {
	t.Helper()
	_, thisFile, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	path := filepath.Join(root, "_submodules", "nixpkgs", "builtins.d.ts")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("could not read builtins.d.ts: %v", err)
	}
	return string(data)
}
