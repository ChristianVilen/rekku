package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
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

func TestLogRotatesWhileTheServerRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	w, err := newRotatingLog(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		w.file.Close()
	})
	write := func(text string) {
		t.Helper()
		if n, err := w.Write([]byte(text)); err != nil || n != len(text) {
			t.Errorf("Write = %d, %v", n, err)
		}
	}
	fill := func() {
		t.Helper()
		if err := os.Truncate(path, maxLogSize+1); err != nil {
			t.Fatal(err)
		}
	}
	want := func(when, text string) {
		t.Helper()
		if data, err := os.ReadFile(path); err != nil || string(data) != text {
			t.Errorf("%s: log = %.40q with %d bytes, %v, want %.40q", when, data, len(data), err, text)
		}
		if info, err := os.Stat(path + ".1"); err != nil || info.Size() != maxLogSize+1 {
			t.Errorf("%s: the old log is not in %s.1: %v", when, filepath.Base(path), err)
		}
	}

	write("first\n")
	fill()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				write("a line\n")
			}
		})
	}
	wg.Wait()
	want("concurrent writes", strings.Repeat("a line\n", 8*50))

	fill()
	write("later\n")
	want("a second rotation", "later\n")
}

func TestLogGoesOnWhenItCannotRotate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.log")
	w, err := newRotatingLog(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
		w.file.Close()
	})
	// A file cannot replace a directory.
	if err := os.Mkdir(path+".1", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxLogSize+1); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("a line\n")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != maxLogSize+1+int64(len("a line\n")) {
		t.Errorf("the line is not in the log: %v", err)
	}
}
