package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type cleanupCandidate struct {
	Path string
	Info os.FileInfo
}

func safeSourceFile(root, path string) (os.FileInfo, error) {
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("el origen ya no es una carpeta regular")
	}
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == "." || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return nil, errors.New("el archivo no esta dentro del origen")
	}
	dir := root
	parts := strings.Split(relative, string(filepath.Separator))
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("la ruta contiene un enlace o no es una carpeta: %s", dir)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("el archivo ya no es un archivo regular")
	}
	return info, nil
}

func sameFileSnapshot(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

// Only explicit decoder/input corruption diagnostics qualify; I/O and codec failures do not.
func (t tools) confirmCorrupt(ctx context.Context, path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	_, readErr := io.Copy(io.Discard, file)
	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return false, err
	}
	output, err := audioCommand(ctx, t.FFmpeg, "-hide_banner", "-loglevel", "error", "-xerror",
		"-nostdin", "-i", path, "-map", "0:a:0", "-f", "null", "-").CombinedOutput()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err == nil {
		return false, errors.New("el archivo se ha decodificado sin errores")
	}
	detail := strings.ToLower(string(output))
	for _, reason := range []string{"permission denied", "i/o error", "input/output error",
		"no such file", "access is denied", "device not ready", "not enough space",
		"unknown decoder", "decoder not found", "unsupported codec", "protocol not found"} {
		if strings.Contains(detail, reason) {
			return false, commandError("verificacion", output, err)
		}
	}
	if strings.Contains(detail, "invalid data found when processing input") ||
		strings.Contains(detail, "invalid pcm packet") {
		return true, nil
	}
	return false, commandError("no se pudo confirmar que el archivo este danado", output, err)
}

func prepareCleanup(ctx context.Context, root string, issues []issue, t tools, progress func(string)) ([]cleanupCandidate, []issue, error) {
	seen := make(map[string]bool)
	var candidates []cleanupCandidate
	var skipped []issue
	for _, item := range issues {
		if ctx.Err() != nil {
			return nil, skipped, ctx.Err()
		}
		key := item.Path
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = true
		progress(item.Path)
		before, err := safeSourceFile(root, item.Path)
		if err == nil {
			var corrupt bool
			corrupt, err = t.confirmCorrupt(ctx, item.Path)
			if err == nil && !corrupt {
				err = errors.New("no se pudo confirmar que el archivo este danado")
			}
		}
		if err == nil {
			var after os.FileInfo
			after, err = safeSourceFile(root, item.Path)
			if err == nil && !sameFileSnapshot(before, after) {
				err = errors.New("el archivo cambio durante la verificacion")
			}
		}
		if ctx.Err() != nil {
			return nil, skipped, ctx.Err()
		}
		if err != nil {
			skipped = append(skipped, issue{Path: item.Path, Message: err.Error()})
			continue
		}
		candidates = append(candidates, cleanupCandidate{Path: item.Path, Info: before})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	return candidates, skipped, nil
}

func removeEmptyParents(root, file string, log func(string) error) (int, error) {
	removed := 0
	for dir := filepath.Dir(file); !samePath(dir, root); dir = filepath.Dir(dir) {
		relative, err := filepath.Rel(root, dir)
		if err != nil || relative == "." || relative == ".." ||
			strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
			return removed, errors.New("la carpeta no esta dentro del origen")
		}
		if _, err := safeSourceFile(root, file); err == nil {
			return removed, errors.New("el archivo reaparecio despues de su eliminacion")
		} else if !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return removed, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return removed, fmt.Errorf("no se eliminara una ruta que no sea una carpeta: %s", dir)
		}
		if err := os.Remove(dir); err != nil {
			entries, readErr := os.ReadDir(dir)
			if readErr == nil && len(entries) > 0 {
				return removed, nil
			}
			return removed, fmt.Errorf("no se pudo eliminar la carpeta vacia [%s]: %w", dir, err)
		}
		removed++
		if err := log("CARPETA VACIA ELIMINADA [" + dir + "]"); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (a *application) removeCandidates(ctx context.Context, root string, candidates []cleanupCandidate) (result error) {
	file, err := os.CreateTemp(root, "wav-converter-limpieza-"+time.Now().Format("20060102-150405")+"-*.log")
	if err != nil {
		return fmt.Errorf("no se pudo crear el registro de eliminacion: %w", err)
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	a.update(func(s *state) { s.LogPath = file.Name() })
	write := func(message string) error {
		if err := logLine(file, message); err != nil {
			return fmt.Errorf("no se pudo escribir el registro de eliminacion: %w", err)
		}
		return nil
	}
	if err := write(fmt.Sprintf("Inicio de eliminacion confirmada. Origen=[%s]; archivos=%d", root, len(candidates))); err != nil {
		return err
	}
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), write("CANCELADO por el usuario."))
		}
		a.update(func(s *state) { s.Current = candidate.Path })
		before, err := safeSourceFile(root, candidate.Path)
		if err == nil && !sameFileSnapshot(candidate.Info, before) {
			err = errors.New("el archivo ha cambiado desde la revision")
		}
		if err == nil {
			var corrupt bool
			corrupt, err = a.tools.confirmCorrupt(ctx, candidate.Path)
			if err == nil && !corrupt {
				err = errors.New("no se pudo confirmar que el archivo siga danado")
			}
		}
		if err == nil {
			var after os.FileInfo
			after, err = safeSourceFile(root, candidate.Path)
			if err == nil && !sameFileSnapshot(candidate.Info, after) {
				err = errors.New("el archivo ha cambiado durante la verificacion")
			}
		}
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), write("CANCELADO por el usuario."))
		}
		if err == nil {
			err = write("INTENTO DE ELIMINACION [" + candidate.Path + "]")
			if err != nil {
				return err
			}
			err = os.Remove(candidate.Path)
		}
		if err != nil {
			if logErr := write(fmt.Sprintf("ERROR [%s]: %s", candidate.Path, err)); logErr != nil {
				return logErr
			}
			a.update(func(s *state) {
				s.CleanupWarnings = append(s.CleanupWarnings, issue{Path: candidate.Path, Message: err.Error()})
			})
			continue
		}
		a.update(func(s *state) { s.CleanupDeleted++ })
		if err := write("ARCHIVO ELIMINADO [" + candidate.Path + "]"); err != nil {
			return err
		}
		removed, err := removeEmptyParents(root, candidate.Path, write)
		a.update(func(s *state) { s.CleanupFolders += removed })
		if err != nil {
			if logErr := write(fmt.Sprintf("ERROR de carpetas [%s]: %s", candidate.Path, err)); logErr != nil {
				return logErr
			}
			a.update(func(s *state) {
				s.CleanupWarnings = append(s.CleanupWarnings, issue{Path: candidate.Path, Message: err.Error()})
			})
		}
	}
	snapshot := a.snapshot()
	return write(fmt.Sprintf("Eliminados: %d; carpetas vacias eliminadas: %d; avisos: %d",
		snapshot.CleanupDeleted, snapshot.CleanupFolders, len(snapshot.CleanupWarnings)))
}
