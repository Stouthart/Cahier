//go:build !linux && !darwin

package main

import (
	"errors"
	"os"
)

// renameNew isn't there on this system: moveNew looks first, and renames then.
func renameNew(_ *os.File, _ string, _ *os.File, _ string) error { return errors.ErrUnsupported }
