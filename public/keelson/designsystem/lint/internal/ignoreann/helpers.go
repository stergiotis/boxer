package ignoreann

import (
	"go/ast"
	"strings"
)

// FindFile returns the enclosing *ast.File from an inspector node stack, or nil.
func FindFile(stack []ast.Node) (file *ast.File) {
	for i := len(stack) - 1; i >= 0; i-- {
		if f, ok := stack[i].(*ast.File); ok {
			file = f
			return
		}
	}
	return
}

// HasPathSuffix reports whether path ends with any of suffixes.
func HasPathSuffix(path string, suffixes []string) (ok bool) {
	for _, suffix := range suffixes {
		if strings.HasSuffix(path, suffix) {
			ok = true
			return
		}
	}
	return
}
