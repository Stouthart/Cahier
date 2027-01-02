package main

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"syscall"
)

// chmod is os.Chmod, a variable as a test has it fail.
var chmod = os.Chmod

// tighten makes a file of secrets readable by its owner alone where it's more open, as one restored from a backup can
// be. Best effort, and said when it fails (a drive without modes). A folder named by mistake is left as it is.
func tighten(path string) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 == 0 {
		return
	}
	if err := chmod(path, fi.Mode().Perm()&0o700); err != nil {
		log.Printf("%s is readable by others, and Cahier couldn't make it its owner's alone: %v", path, err)
	}
}

// dropFile removes a file, and says so in the log when it can't for another reason than that it's gone already.
func dropFile(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Print(err) // remove <path>: why
	}
}

// writeFile writes b to name by way of a file beside it, so a crash leaves the old one or the new one, never half:
// on the drive before it takes the name, so a power cut right after can't leave the name with an empty file; then the
// folder is flushed too, so the name itself outlasts one. Where that last flush fails, the save still stands and the
// log says so: the new file is in place, but a power cut right then could bring back the one before.
func writeFile(name string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".cahier-write-*.tmp")
	if err != nil {
		return err
	}
	defer dropFile(tmp.Name()) // gone already once renamed
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), name); err != nil {
		return err
	}
	// It has its name now: saved, whatever comes of the folder's flush. One that fails is said, not returned, or the
	// caller would keep the file before while the drive, and the next start, have the new one.
	if err := syncDir(filepath.Dir(name)); err != nil {
		log.Printf("%s is saved, but its folder couldn't be flushed to the drive: %v", name, err)
	}
	return nil
}

// syncDir has a folder's names on the drive: a file just renamed in it stays so after a power cut. A drive whose
// file system can't do that for a folder isn't an error: the rename is as safe as that drive makes it. A variable, as
// a test has it fail.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	return err
}
