package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestTakeSnapshotFiltersFilesAndDirs(t *testing.T) {
	root := t.TempDir()

	// Watched files.
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example\n")
	writeTestFile(t, filepath.Join(root, "go.sum"), "")
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n")
	writeTestFile(t, filepath.Join(root, "internal", "api", "server.go"), "package api\n")

	// Ignored files and directories.
	writeTestFile(t, filepath.Join(root, "README.md"), "# readme\n")
	writeTestFile(t, filepath.Join(root, ".hidden.go"), "package hidden\n")
	writeTestFile(t, filepath.Join(root, ".git", "config.go"), "package git\n")
	writeTestFile(t, filepath.Join(root, ".cache", "cached.go"), "package cache\n")
	writeTestFile(t, filepath.Join(root, "bin", "rekku.go"), "package bin\n")
	writeTestFile(t, filepath.Join(root, "vendor", "dep", "dep.go"), "package dep\n")

	snap, err := takeSnapshot(root)
	if err != nil {
		t.Fatalf("takeSnapshot: %v", err)
	}

	var got []string
	for p := range snap {
		got = append(got, p)
	}
	slices.Sort(got)

	want := []string{
		"go.mod",
		"go.sum",
		"internal/api/server.go",
		"main.go",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("watched files = %v, want %v", got, want)
	}
}

func TestDiffSnapshots(t *testing.T) {
	root := t.TempDir()

	mainFile := filepath.Join(root, "main.go")
	helperFile := filepath.Join(root, "internal", "helper.go")
	removedFile := filepath.Join(root, "old.go")
	addedFile := filepath.Join(root, "internal", "new.go")
	modFile := filepath.Join(root, "go.mod")

	writeTestFile(t, mainFile, "package main\n")
	writeTestFile(t, helperFile, "package internal\n")
	writeTestFile(t, removedFile, "package main\n")
	writeTestFile(t, modFile, "module example\n")

	before, err := takeSnapshot(root)
	if err != nil {
		t.Fatalf("before snapshot: %v", err)
	}

	// No changes yet.
	if diff := diffSnapshots(before, before); len(diff) != 0 {
		t.Fatalf("expected empty diff, got %v", diff)
	}

	// 1. Modify content (size changes).
	writeTestFile(t, mainFile, "package main\n// updated\n")

	// 2. Touch mtime without changing size.
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(helperFile, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	// 3. Remove a file.
	if err := os.Remove(removedFile); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// 4. Add a new watched file and an ignored file.
	writeTestFile(t, addedFile, "package internal\n")
	writeTestFile(t, filepath.Join(root, "notes.txt"), "ignored\n")

	after, err := takeSnapshot(root)
	if err != nil {
		t.Fatalf("after snapshot: %v", err)
	}

	got := diffSnapshots(before, after)
	want := []string{
		"internal/helper.go",
		"internal/new.go",
		"main.go",
		"old.go",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("diff = %v, want %v", got, want)
	}
}

func TestTakeSnapshotMissingRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := takeSnapshot(missing); err == nil {
		t.Fatal("expected error for missing root, got nil")
	}
}
