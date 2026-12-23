// Package atomicfile writes files so that a crash never leaves a part of one.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write writes data to a temporary file in the same directory and renames it
// to path, so that a crash leaves the old file or the new file, never a part.
// The file has mode 0600.
func Write(path string, data []byte) (err error) {
	// CreateTemp makes the file with mode 0600.
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
