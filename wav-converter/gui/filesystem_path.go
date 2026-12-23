package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func existingFilesystemPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("indica una ruta para consultar el sistema de archivos")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("no se pudo resolver la ruta: %w", err)
	}
	for {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("no se pudo acceder a %s: %w", path, err)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", fmt.Errorf("no se encontro un volumen existente para %s", path)
		}
		path = parent
	}
}
