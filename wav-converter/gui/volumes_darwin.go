package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func mountedFolders() ([]folder, []string) {
	mounts := []folder{{Name: "/", Path: "/"}, {Name: "/Volumes", Path: "/Volumes"}}
	entries, err := os.ReadDir("/Volumes")
	if err != nil {
		return mounts, []string{fmt.Sprintf("No se pudieron enumerar los volumenes montados: %v", err)}
	}
	var warnings []string
	for _, entry := range entries {
		path := filepath.Join("/Volumes", entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("No se pudo consultar el volumen %s: %v", path, err))
			continue
		}
		if info.IsDir() {
			mounts = append(mounts, folder{Name: fmt.Sprintf("%s (%s)", entry.Name(), path), Path: path})
		}
	}
	return mounts, warnings
}
