//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

func audioCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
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
