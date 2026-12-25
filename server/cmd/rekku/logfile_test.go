package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Rekku", "server.log")
	write := func(text string) {
		t.Helper()
		f, err := openLog(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	want := func(path, text string) {
		t.Helper()
		if data, err := os.ReadFile(path); err != nil || string(data) != text {
			t.Errorf("%s = %.40q, %v, want %q", filepath.Base(path), data, err, text)
		}
	}

	write("first\n")
	write("second\n")
	want(path, "first\nsecond\n")
	for path, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: mode = %v, %v, want %v", path, info.Mode().Perm(), err, mode)
		}
	}

	if err := os.Truncate(path, maxLogSize+1); err != nil {
		t.Fatal(err)
	}
	write("third\n")
	want(path, "third\n")
	if info, err := os.Stat(path + ".1"); err != nil || info.Size() != maxLogSize+1 {
		t.Errorf("the old log is not in %s.1: %v", filepath.Base(path), err)
	}
}
