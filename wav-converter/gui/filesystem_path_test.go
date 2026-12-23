package main

import (
	"path/filepath"
	"testing"
)

func TestFilesystemForNewDestinationUsesExistingParentVolume(t *testing.T) {
	root := t.TempDir()
	expected, err := filesystemForPath(root)
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "new", "nested", "WAV-CDJ")
	actual, err := filesystemForPath(destination)
	if err != nil {
		t.Fatal(err)
	}
	if actual != expected {
		t.Fatalf("sistema de archivos inesperado: got %q, want %q", actual, expected)
	}
}
