package identity

import "os"

// ownedByUser says no for every file: a FileInfo on Windows does not hold the owner, so
// git is asked.
func ownedByUser(os.FileInfo) bool { return false }

// onOneFilesystem says yes: git on Windows sees no such boundary either.
func onOneFilesystem(_, _ os.FileInfo) bool { return true }
