//go:build !windows

package identity

import (
	"os"
	"syscall"
)

// ownedByUser reports whether fi belongs to the user this process runs as. For root it
// says no: git has its own rule for a root that came from sudo.
func ownedByUser(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && os.Geteuid() != 0 && int64(st.Uid) == int64(os.Geteuid())
}
