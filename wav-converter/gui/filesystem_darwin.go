//go:build darwin

package main

import (
	"errors"
	"fmt"
	"syscall"
)

func filesystemForPath(path string) (string, error) {
	path, err := existingFilesystemPath(path)
	if err != nil {
		return "", err
	}
	var info syscall.Statfs_t
	if err := syscall.Statfs(path, &info); err != nil {
		return "", fmt.Errorf("no se pudo consultar el sistema de archivos de %s: %w", path, err)
	}
	var name []byte
	for _, value := range info.Fstypename {
		if value == 0 {
			break
		}
		name = append(name, byte(value))
	}
	if len(name) == 0 {
		return "", errors.New("macOS no devolvio el tipo de sistema de archivos")
	}
	filesystem := string(name)
	if filesystem == "msdos" {
		filesystem = "FAT (MS-DOS; subtipo no disponible)"
	}
	return filesystem, nil
}
