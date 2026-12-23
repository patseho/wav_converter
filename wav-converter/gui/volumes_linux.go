package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func mountField(value string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(value)
}

func linuxMounts(data string, labels map[string]string) []folder {
	var mounts []folder
	seen := map[string]bool{}
	for _, line := range strings.Split(data, "\n") {
		parts := strings.SplitN(line, " - ", 2)
		if len(parts) != 2 {
			continue
		}
		before, after := strings.Fields(parts[0]), strings.Fields(parts[1])
		if len(before) < 5 || len(after) < 2 {
			continue
		}
		path, device := mountField(before[4]), mountField(after[1])
		if path == "/" || seen[path] {
			continue
		}
		mountedExternal := strings.HasPrefix(path, "/media/") ||
			strings.HasPrefix(path, "/run/media/") || strings.HasPrefix(path, "/mnt/")
		if !mountedExternal && !strings.HasPrefix(device, "/dev/") {
			continue
		}
		label := labels[device]
		if label == "" {
			label = filepath.Base(path) + " (etiqueta no disponible)"
		}
		mounts = append(mounts, folder{
			Name: fmt.Sprintf("%s (%s)", label, path), Path: path,
			FileSystem: linuxFilesystemName(after[0]),
		})
		seen[path] = true
	}
	return mounts
}

func mountedFolders() ([]folder, []string) {
	var mounts []folder
	for _, path := range []string{"/", "/media", "/run/media", "/mnt"} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			mounts = append(mounts, folder{Name: path, Path: path})
		}
	}
	var warnings []string
	labels := map[string]string{}
	entries, err := os.ReadDir("/dev/disk/by-label")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		warnings = append(warnings, fmt.Sprintf("No se pudieron leer las etiquetas de disco: %v", err))
	}
	for _, entry := range entries {
		device, err := filepath.EvalSymlinks(filepath.Join("/dev/disk/by-label", entry.Name()))
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("No se pudo leer la etiqueta %s: %v", entry.Name(), err))
			continue
		}
		labels[device] = entry.Name()
	}
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("No se pudieron enumerar los volumenes montados: %v", err))
		return mounts, warnings
	}
	return append(mounts, linuxMounts(string(data), labels)...), warnings
}
