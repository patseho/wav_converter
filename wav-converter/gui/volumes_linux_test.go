package main

import (
	"reflect"
	"testing"
)

func TestLinuxMountsShowLabelsAndPreserveMountPaths(t *testing.T) {
	data := `20 1 8:1 / / rw - ext4 /dev/sda1 rw
21 1 8:2 / /media/user/DJ\040USB rw - vfat /dev/sdb1 rw
22 1 8:2 / /media/user/DJ\040USB rw - vfat /dev/sdb1 rw
23 1 0:44 / /mnt/network\040drive rw - 9p shared rw
24 1 8:3 / /srv/archive rw - ext4 /dev/sdc1 rw
25 1 0:9 / /proc rw - proc proc rw`
	result := linuxMounts(data, map[string]string{
		"/dev/sdb1": "Música USB",
		"/dev/sdc1": "Archivo",
	})
	expected := []folder{
		{Name: "Música USB (/media/user/DJ USB)", Path: "/media/user/DJ USB", FileSystem: "FAT (vfat; subtipo no disponible)"},
		{Name: "network drive (etiqueta no disponible) (/mnt/network drive)", Path: "/mnt/network drive", FileSystem: "9p"},
		{Name: "Archivo (/srv/archive)", Path: "/srv/archive", FileSystem: "ext4"},
	}
	if !reflect.DeepEqual(result, expected) {
		t.Fatalf("volumenes incorrectos: %#v", result)
	}
}
