//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

func audioCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

func nativeFolderPickerAvailable() bool {
	if runtime.GOOS == "darwin" {
		_, err := exec.LookPath("osascript")
		return err == nil
	}
	for _, name := range []string{"zenity", "kdialog", "yad", "qarma"} {
		if _, err := exec.LookPath(name); err == nil {
			return true
		}
	}
	return false
}

func pickFolder(ctx context.Context, target, initialPath string) (string, bool, error) {
	if runtime.GOOS == "darwin" {
		return pickMacFolder(ctx, target, initialPath)
	}
	return pickLinuxFolder(ctx, target, initialPath)
}

func pickMacFolder(ctx context.Context, target, initialPath string) (string, bool, error) {
	script := `on run argv
set targetName to item 1 of argv
set initialPath to item 2 of argv
if targetName is "source" then
  set promptText to "Selecciona la carpeta de origen"
else
  set promptText to "Selecciona la carpeta de destino"
end if
try
  if initialPath is not "" then
    try
      set initialLocation to (POSIX file initialPath) as alias
    on error
      set initialLocation to path to home folder
    end try
    set selectedFolder to choose folder with prompt promptText default location initialLocation
  else
    set selectedFolder to choose folder with prompt promptText
  end if
on error number -128
  return ""
end try
return POSIX path of selectedFolder
end run`
	command := exec.CommandContext(ctx, "osascript", "-e", script, target, initialPath)
	output, err := command.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		var detail []byte
		if exitErr, ok := err.(*exec.ExitError); ok {
			detail = exitErr.Stderr
		}
		return "", false, commandError("selector de carpetas de macOS", detail, err)
	}
	path := strings.TrimRight(string(output), "\r\n")
	return path, path != "", nil
}

func pickLinuxFolder(ctx context.Context, target, initialPath string) (string, bool, error) {
	title := "Selecciona la carpeta de origen"
	if target == "destination" {
		title = "Selecciona la carpeta de destino"
	}
	for _, name := range []string{"zenity", "kdialog", "yad", "qarma"} {
		program, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		var args []string
		switch name {
		case "kdialog":
			start := initialPath
			if start == "" {
				start, err = os.UserHomeDir()
				if err != nil {
					return "", false, err
				}
			}
			args = []string{"--getexistingdirectory", start, "--title", title}
		case "yad":
			args = []string{"--file", "--directory", "--title", title}
			if initialPath != "" {
				args = append(args, "--filename="+initialPath)
			}
		default:
			args = []string{"--file-selection", "--directory", "--title=" + title}
			if initialPath != "" {
				args = append(args, "--filename="+initialPath)
			}
		}
		command := exec.CommandContext(ctx, program, args...)
		output, err := command.Output()
		if err == nil {
			path := strings.TrimRight(string(output), "\r\n")
			return path, path != "", nil
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return "", false, nil
		}
		var detail []byte
		if exitErr, ok := err.(*exec.ExitError); ok {
			detail = exitErr.Stderr
		}
		return "", false, commandError(name, detail, err)
	}
	return "", false, errors.New("no se encontro zenity, kdialog, yad ni qarma")
}

func publish(temporary, target string, overwrite bool) error {
	if overwrite {
		return os.Rename(temporary, target)
	}
	// Reserve the name exclusively, including on FAT/exFAT without hard links.
	reserved, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	closeErr := reserved.Close()
	if closeErr == nil {
		if err := os.Rename(temporary, target); err == nil {
			return nil
		} else {
			closeErr = err
		}
	}
	if err := os.Remove(target); err != nil {
		return errors.Join(closeErr, fmt.Errorf("%w: destino reservado: %w", errTemporaryCleanup, err))
	}
	return closeErr
}

func openURL(url string) error {
	if runtime.GOOS == "darwin" {
		return startBrowserCommand(exec.Command("open", url), url)
	}
	var lastError error
	for _, command := range [][]string{{"xdg-open", url}, {"gio", "open", url}} {
		if _, err := exec.LookPath(command[0]); err != nil {
			lastError = err
			continue
		}
		if err := startBrowserCommand(exec.Command(command[0], command[1:]...), url); err == nil {
			return nil
		} else {
			lastError = err
		}
	}
	return fmt.Errorf("no se pudo abrir el navegador: %w", lastError)
}

func showFatal(message string) {
	fmt.Fprintln(os.Stderr, message)
	if runtime.GOOS == "darwin" {
		script := `on run argv
display alert "wav-converter" message (item 1 of argv) as critical
end run`
		if err := exec.Command("osascript", "-e", script, message).Run(); err != nil {
			fmt.Fprintln(os.Stderr, "No se pudo mostrar el aviso:", err)
		}
	}
}
