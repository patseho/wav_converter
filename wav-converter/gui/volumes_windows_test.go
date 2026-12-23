package main

import (
	"errors"
	"reflect"
	"testing"
)

func TestDriveFoldersPreservePathsAndShowLabels(t *testing.T) {
	mask := uint32(1<<2 | 1<<3 | 1<<4 | 1<<5)
	names := map[string]string{
		`C:\`: "Windows",
		`D:\`: "Música USB",
		`E:\`: "",
	}
	result := driveFolders(mask, func(path string) (string, string, error) {
		if path == `F:\` {
			return "", "", errors.New("unidad no disponible")
		}
		return names[path], "NTFS", nil
	})
	expected := []folder{
		{Name: `Windows (C:\)`, Path: `C:\`, FileSystem: "NTFS"},
		{Name: `Música USB (D:\)`, Path: `D:\`, FileSystem: "NTFS"},
		{Name: `Sin etiqueta (E:\)`, Path: `E:\`, FileSystem: "NTFS"},
		{Name: `Etiqueta no disponible (F:\)`, Path: `F:\`, FileSystem: "No disponible"},
	}
	if !reflect.DeepEqual(result, expected) {
		t.Fatalf("unidades incorrectas: %#v", result)
	}
}
