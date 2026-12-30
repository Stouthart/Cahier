//go:build !linux && !darwin

package main

import "io/fs"

// fileID has nothing more to tell files apart by here than their size and time, which binContents has already.
func fileID(fs.FileInfo) string { return "" }
