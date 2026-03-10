package treesitter_nix

// #cgo CFLAGS: -std=c11 -I${SRCDIR}
// #include "tree_sitter/parser.h"
// extern const TSLanguage *tree_sitter_nix(void);
import "C"
import (
	"unsafe"

	sitter "github.com/smacker/go-tree-sitter"
)

func GetLanguage() *sitter.Language {
	ptr := unsafe.Pointer(C.tree_sitter_nix())
	return sitter.NewLanguage(ptr)
}
