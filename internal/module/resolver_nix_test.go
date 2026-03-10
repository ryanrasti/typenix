package module

import (
	"testing"

	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs"
	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

type testResolutionHost struct {
	fs  vfs.FS
	cwd string
}

func (h *testResolutionHost) FS() vfs.FS              { return h.fs }
func (h *testResolutionHost) GetCurrentDirectory() string { return h.cwd }

func TestResolveNixDefaultNix(t *testing.T) {
	t.Parallel()

	fs := vfstest.FromMap(map[string]string{
		"/project/src/main.nix":        "",
		"/project/lib/default.nix":     "",
		"/project/lib/lists.nix":       "",
	}, true)

	opts := &core.CompilerOptions{}
	opts.ModuleResolution = core.ModuleResolutionKindBundler

	host := &testResolutionHost{fs: fs, cwd: "/project"}
	resolver := NewResolver(host, opts, "", "")

	tests := []struct {
		name           string
		moduleName     string
		containingFile string
		wantResolved   string
	}{
		{
			name:           "directory resolves to default.nix",
			moduleName:     "../lib",
			containingFile: "/project/src/main.nix",
			wantResolved:   "/project/lib/default.nix",
		},
		{
			name:           "explicit .nix file resolves directly",
			moduleName:     "../lib/lists.nix",
			containingFile: "/project/src/main.nix",
			wantResolved:   "/project/lib/lists.nix",
		},
		{
			name:           "non-existent directory returns unresolved",
			moduleName:     "../nonexistent",
			containingFile: "/project/src/main.nix",
			wantResolved:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result, _ := resolver.ResolveModuleName(tt.moduleName, tt.containingFile, core.ResolutionModeNone, nil)
			if tt.wantResolved == "" {
				if result != nil && result.IsResolved() {
					t.Errorf("expected unresolved, got: %s", result.ResolvedFileName)
				}
			} else {
				if result == nil || !result.IsResolved() {
					t.Fatalf("expected resolved to %s, got unresolved", tt.wantResolved)
				}
				if result.ResolvedFileName != tt.wantResolved {
					t.Errorf("expected %s, got %s", tt.wantResolved, result.ResolvedFileName)
				}
			}
		})
	}
}

func TestNixJSExtension(t *testing.T) {
	t.Parallel()
	opts := &core.CompilerOptions{}
	got := TryGetJSExtensionForFile("foo.nix", opts)
	if got != tspath.ExtensionJs {
		t.Errorf("TryGetJSExtensionForFile(foo.nix) = %q, want %q", got, tspath.ExtensionJs)
	}
}

func TestNixResolutionDiagnostic(t *testing.T) {
	t.Parallel()
	opts := &core.CompilerOptions{}
	resolved := &ResolvedModule{Extension: tspath.ExtensionNix}
	diag := GetResolutionDiagnostic(opts, resolved, nil)
	if diag != nil {
		t.Errorf("GetResolutionDiagnostic for .nix = %v, want nil", diag)
	}
}
