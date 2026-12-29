package main

import (
	"os"
	"path/filepath"
	"testing"
)

// newTestVault is a vault in a new folder, with the notes given (path: text) in it.
func newTestVault(t *testing.T, notes ...string) *vault {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i+1 < len(notes); i += 2 {
		p := filepath.Join(dir, filepath.FromSlash(notes[i]))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(notes[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := openVault(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.close)
	return v
}
