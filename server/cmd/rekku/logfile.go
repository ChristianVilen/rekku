package main

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
)

const (
	// defaultLog is the value of -log-file for the default path. The plist of
	// the launch agent uses it, because launchd does not expand "~".
	defaultLog = "default"
	maxLogSize = 5 << 20
)

// logToFile sends the log, and the trace of a crash, to the file at path
// instead of the terminal.
func logToFile(path string) error {
	if path == defaultLog {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		// Keep in sync with logFile in MenuBarModel.swift.
		path = filepath.Join(home, "Library", "Logs", "Rekku", "server.log")
	}
	f, err := openLog(path)
	if err != nil {
		return err
	}
	log.SetOutput(f)
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

// openLog opens the log file at path for appending. It first moves a large one
// to path.1.
func openLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil && info.Size() > maxLogSize {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}
