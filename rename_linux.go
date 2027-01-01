package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// renameNew gives the file a in the folder from the name b in the folder to, in one step that never replaces a file:
// fs.ErrExist where there's one of that name.
func renameNew(from *os.File, a string, to *os.File, b string) error {
	return unix.Renameat2(int(from.Fd()), a, int(to.Fd()), b, unix.RENAME_NOREPLACE)
}
