package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func mountedFolders() ([]folder, []string) {
	mounts := []folder{{Name: "/", Path: "/"}, {Name: "/Volumes", Path: "/Volumes"}}
	var warnings []string
	for index := range mounts {
		filesystem, err := filesystemForPath(mounts[index].Path)
		if err != nil {
			mounts[index].FileSystem = "No disponible"
			warnings = append(warnings, fmt.Sprintf("No se pudo consultar el volumen %s: %v", mounts[index].Path, err))
			continue
		}
		mounts[index].FileSystem = filesystem
	}
	entries, err := os.ReadDir("/Volumes")
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("No se pudieron enumerar los volumenes montados: %v", err))
		return mounts, warnings
	}
	for _, entry := range entries {
		path := filepath.Join("/Volumes", entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("No se pudo consultar el volumen %s: %v", path, err))
			continue
		}
		if info.IsDir() {
			filesystem, err := filesystemForPath(path)
			if err != nil {
				filesystem = "No disponible"
				warnings = append(warnings, fmt.Sprintf("No se pudo consultar el volumen %s: %v", path, err))
			}
			mounts = append(mounts, folder{
				Name: fmt.Sprintf("%s (%s)", entry.Name(), path), Path: path, FileSystem: filesystem,
			})
		}
	}
	return mounts, warnings
}
