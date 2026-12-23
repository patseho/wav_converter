package main

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"
)

func audioCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, name, args...)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	return command
}

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	replaceFile          = kernel32.NewProc("ReplaceFileW")
	getDrives            = kernel32.NewProc("GetLogicalDrives")
	getVolumeInformation = kernel32.NewProc("GetVolumeInformationW")
	getDriveType         = kernel32.NewProc("GetDriveTypeW")
	setThreadErrorMode   = kernel32.NewProc("SetThreadErrorMode")
)

func publish(temporary, target string, overwrite bool) error {
	from, err := syscall.UTF16PtrFromString(temporary)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	if !overwrite {
		return syscall.MoveFile(from, to)
	}
	ok, _, callErr := replaceFile.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), 0, 0, 0, 0)
	if ok == 0 {
		return fmt.Errorf("no se pudo sustituir el original: %w", callErr)
	}
	return nil
}

func volumeLabel(path string) (name string, resultErr error) {
	root, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	// Removable drives without media must not display a blocking system dialog.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var previous uint32
	ok, _, callErr := setThreadErrorMode.Call(1, uintptr(unsafe.Pointer(&previous)))
	if ok == 0 {
		return "", callErr
	}
	defer func() {
		if ok, _, err := setThreadErrorMode.Call(uintptr(previous), 0); ok == 0 {
			name = ""
			resultErr = fmt.Errorf("no se pudo restaurar el modo de errores: %w", err)
		}
	}()
	if kind, _, _ := getDriveType.Call(uintptr(unsafe.Pointer(root))); kind == 4 {
		return "", fmt.Errorf("unidad de red")
	}
	var label [261]uint16
	ok, _, callErr = getVolumeInformation.Call(
		uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)),
		0, 0, 0, 0, 0)
	if ok == 0 {
		return "", callErr
	}
	return syscall.UTF16ToString(label[:]), nil
}

func driveFolders(mask uint32, labelFor func(string) (string, error)) []folder {
	var result []folder
	for index := 0; index < 26; index++ {
		if mask&(1<<index) != 0 {
			path := fmt.Sprintf("%c:\\", 'A'+index)
			label, err := labelFor(path)
			if err != nil {
				label = "Etiqueta no disponible"
			} else if label == "" {
				label = "Sin etiqueta"
			}
			result = append(result, folder{Name: fmt.Sprintf("%s (%s)", label, path), Path: path})
		}
	}
	return result
}

func mountedFolders() ([]folder, []string) {
	mask, _, err := getDrives.Call()
	if mask == 0 {
		return nil, []string{fmt.Sprintf("No se pudieron enumerar las unidades: %v", err)}
	}
	return driveFolders(uint32(mask), volumeLabel), nil
}

func openURL(url string) error {
	return startBrowserCommand(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url), url)
}

func showFatal(message string) {
	text, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		fmt.Println(message)
		return
	}
	title, _ := syscall.UTF16PtrFromString("wav-converter")
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(
		0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
}
