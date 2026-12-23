//go:build linux

package main

import (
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
	switch uint64(info.Type) {
	case 0x5346544e:
		return "NTFS", nil
	case 0x2011bab0:
		return "exFAT", nil
	case 0x4d44:
		return "FAT (vfat; subtipo no disponible)", nil
	case 0x482b:
		return "HFS+", nil
	case 0xef53:
		return "ext (subtipo no disponible)", nil
	case 0x9123683e:
		return "Btrfs", nil
	case 0x58465342:
		return "XFS", nil
	case 0x01021994:
		return "tmpfs", nil
	default:
		return fmt.Sprintf("Desconocido (0x%X)", uint64(info.Type)), nil
	}
}

func linuxFilesystemName(name string) string {
	switch name {
	case "vfat":
		return "FAT (vfat; subtipo no disponible)"
	case "ntfs", "ntfs3":
		return "NTFS"
	case "exfat":
		return "exFAT"
	case "hfsplus":
		return "HFS+"
	case "fuseblk":
		return "FUSE block (subtipo no disponible)"
	default:
		return name
	}
}
