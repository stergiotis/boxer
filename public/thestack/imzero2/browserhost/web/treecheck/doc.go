// Package treecheck holds the checks of the tab's file tree (ADR-0418, proposed): the
// in-memory tree in bridge.mjs and the WASI file and path calls the shim
// answers from it. The checks are ordinary Go tests that use package os, and
// they mean something only where package os reaches that tree, so they are
// built for wasip1 alone; the integration test in package tabhost compiles
// them and runs the binary in a browser, on the shim. A native `go test`
// finds no tests here.
package treecheck
