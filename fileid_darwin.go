package main

import (
	"fmt"
	"io/fs"
	"syscall"
)

// fileID is what tells one file from another at the same path: its device and inode, and when it last changed, which
// no one can set.
func fileID(info fs.FileInfo) string {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprint(st.Dev, ":", st.Ino, ":", st.Ctimespec.Sec, ".", st.Ctimespec.Nsec)
	}
	return ""
}
