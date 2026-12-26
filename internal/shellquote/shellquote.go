// Package shellquote holds the one quoting rule for a path that ends up in a
// POSIX shell. It is a leaf package so that both internal/hook and
// internal/install can use it: internal/hook's tests import internal/install, so
// neither of the two can be the other's home for it.
package shellquote

import "strings"

// Single returns s as one POSIX shell word: wrapped in single quotes, with each
// embedded single quote written as close-quote, backslash-quote, reopen-quote. It
// serves every path Director prints for a human to paste into a shell (the Codex
// --add-dir line of the protocol and of doctor) and every path it writes into a
// command a harness runs through a shell.
func Single(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
