//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func installDialog(t *testing.T, directory, name, script string) {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxFolderPickerUsesNativeDialog(t *testing.T) {
	directory := t.TempDir()
	argsPath := filepath.Join(t.TempDir(), "arguments.txt")
	t.Setenv("PATH", directory)
	t.Setenv("WAV_PICKER_ARGS", argsPath)
	t.Setenv("WAV_PICKER_RESULT", "/media/DJ Drive/converted")
	installDialog(t, directory, "zenity", `printf '%s\n' "$@" > "$WAV_PICKER_ARGS"
printf '%s\n' "$WAV_PICKER_RESULT"`)

	path, selected, err := pickLinuxFolder(context.Background(), "destination", "/media/DJ Drive")
	if err != nil || !selected || path != "/media/DJ Drive/converted" {
		t.Fatalf("seleccion nativa inesperada: path=%q selected=%v error=%v", path, selected, err)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"--file-selection", "--directory", "--title=Selecciona la carpeta de destino",
		"--filename=/media/DJ Drive",
	} {
		if !strings.Contains(string(args), expected) {
			t.Fatalf("falta el argumento %q: %s", expected, args)
		}
	}
}

func TestLinuxFolderPickerHandlesCancellationAndMissingDialog(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("PATH", directory)
	installDialog(t, directory, "zenity", "exit 1")
	path, selected, err := pickLinuxFolder(context.Background(), "source", "")
	if err != nil || selected || path != "" {
		t.Fatalf("cancelacion inesperada: path=%q selected=%v error=%v", path, selected, err)
	}

	if err := os.Remove(filepath.Join(directory, "zenity")); err != nil {
		t.Fatal(err)
	}
	if nativeFolderPickerAvailable() {
		t.Fatal("se detecto un selector nativo inexistente")
	}
	if _, _, err := pickLinuxFolder(context.Background(), "source", ""); err == nil {
		t.Fatal("no se informo que falta un selector nativo")
	}
}

func TestLinuxFolderPickerReportsDialogErrors(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("PATH", directory)
	installDialog(t, directory, "zenity", "echo 'display error' >&2\nexit 2")
	_, _, err := pickLinuxFolder(context.Background(), "source", "")
	if err == nil || !strings.Contains(err.Error(), "display error") {
		t.Fatalf("no se informo el error del selector: %v", err)
	}
}
