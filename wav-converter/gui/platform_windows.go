package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

func audioCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, name, args...)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	return command
}

func nativeFolderPickerAvailable() bool {
	_, err := exec.LookPath("powershell.exe")
	return err == nil
}

var runWindowsFolderPicker = windowsFolderPicker

func pickFolder(ctx context.Context, target, initialPath string) (string, bool, error) {
	return runWindowsFolderPicker(ctx, target, initialPath)
}

func windowsFolderPicker(ctx context.Context, target, initialPath string) (string, bool, error) {
	request, err := json.Marshal(struct {
		Target      string `json:"target"`
		InitialPath string `json:"initialPath"`
	}{Target: target, InitialPath: initialPath})
	if err != nil {
		return "", false, err
	}
	script := `$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
Add-Type -AssemblyName System.Windows.Forms
$request = [Console]::In.ReadToEnd() | ConvertFrom-Json
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = if ($request.target -eq 'source') { 'Selecciona la carpeta de origen' } else { 'Selecciona la carpeta de destino' }
$dialog.ShowNewFolderButton = $request.target -eq 'destination'
if ([System.IO.Directory]::Exists($request.initialPath)) { $dialog.SelectedPath = $request.initialPath }
if ($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
  [Console]::Out.Write($dialog.SelectedPath)
}
$dialog.Dispose()`
	command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-STA", "-NonInteractive",
		"-WindowStyle", "Hidden", "-Command", script)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	command.Stdin = strings.NewReader(string(request))
	output, err := command.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		var detail []byte
		if exitErr, ok := err.(*exec.ExitError); ok {
			detail = exitErr.Stderr
		}
		return "", false, commandError("selector de carpetas de Windows", detail, err)
	}
	path := strings.TrimRight(string(output), "\r\n")
	if path == "" {
		return "", false, nil
	}
	return path, true, nil
}

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	replaceFile          = kernel32.NewProc("ReplaceFileW")
	getDrives            = kernel32.NewProc("GetLogicalDrives")
	getVolumePathName    = kernel32.NewProc("GetVolumePathNameW")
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

func volumeInformation(path string) (name, filesystem string, resultErr error) {
	input, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", "", err
	}
	// Removable drives without media must not display a blocking system dialog.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var previous uint32
	ok, _, callErr := setThreadErrorMode.Call(1, uintptr(unsafe.Pointer(&previous)))
	if ok == 0 {
		return "", "", callErr
	}
	defer func() {
		if ok, _, err := setThreadErrorMode.Call(uintptr(previous), 0); ok == 0 {
			name = ""
			filesystem = ""
			resultErr = fmt.Errorf("no se pudo restaurar el modo de errores: %w", err)
		}
	}()
	var volumeRoot [261]uint16
	ok, _, callErr = getVolumePathName.Call(
		uintptr(unsafe.Pointer(input)), uintptr(unsafe.Pointer(&volumeRoot[0])), uintptr(len(volumeRoot)))
	if ok == 0 {
		return "", "", fmt.Errorf("no se pudo localizar el volumen: %w", callErr)
	}
	root := uintptr(unsafe.Pointer(&volumeRoot[0]))
	if kind, _, _ := getDriveType.Call(root); kind == 4 {
		return "", "", fmt.Errorf("unidad de red")
	}
	var label [261]uint16
	var fileSystemName [261]uint16
	ok, _, callErr = getVolumeInformation.Call(
		root, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)),
		0, 0, 0, uintptr(unsafe.Pointer(&fileSystemName[0])), uintptr(len(fileSystemName)))
	if ok == 0 {
		return "", "", fmt.Errorf("no se pudo consultar el volumen: %w", callErr)
	}
	return syscall.UTF16ToString(label[:]), syscall.UTF16ToString(fileSystemName[:]), nil
}

func filesystemForPath(path string) (string, error) {
	path, err := existingFilesystemPath(path)
	if err != nil {
		return "", err
	}
	_, filesystem, err := volumeInformation(path)
	if err != nil {
		return "", fmt.Errorf("no se pudo consultar el sistema de archivos: %w", err)
	}
	return filesystem, nil
}

func driveFolders(mask uint32, informationFor func(string) (string, string, error)) []folder {
	var result []folder
	for index := 0; index < 26; index++ {
		if mask&(1<<index) != 0 {
			path := fmt.Sprintf("%c:\\", 'A'+index)
			label, filesystem, err := informationFor(path)
			if err != nil {
				label = "Etiqueta no disponible"
				filesystem = "No disponible"
			} else if label == "" {
				label = "Sin etiqueta"
			}
			result = append(result, folder{
				Name: fmt.Sprintf("%s (%s)", label, path), Path: path, FileSystem: filesystem,
			})
		}
	}
	return result
}

func mountedFolders() ([]folder, []string) {
	mask, _, err := getDrives.Call()
	if mask == 0 {
		return nil, []string{fmt.Sprintf("No se pudieron enumerar las unidades: %v", err)}
	}
	return driveFolders(uint32(mask), volumeInformation), nil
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
