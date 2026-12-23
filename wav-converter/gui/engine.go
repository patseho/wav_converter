package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type config struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Mode        string `json:"mode"`
}

type summary struct {
	Detected    int `json:"detected"`
	Convertible int `json:"convertible"`
	Compatible  int `json:"compatible"`
	Existing    int `json:"existing"`
	Errors      int `json:"errors"`
}

type issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type job struct {
	Source   string
	Target   string
	Size     int64
	Modified time.Time
}

type plan struct {
	Config  config
	Summary summary
	Jobs    []job
	Issues  []issue
	Cache   *analysisCache
}

type cachedAudio struct {
	Info       os.FileInfo
	Compatible bool
}

type analysisCache struct {
	Source       string
	Sources      map[string]cachedAudio
	Destinations map[string]cachedAudio
}

type tools struct {
	FFmpeg  string
	FFprobe string
}

var errTemporaryCleanup = errors.New("no se pudo limpiar un archivo temporal")

type audioInfo struct {
	Streams []struct {
		Codec    string `json:"codec_name"`
		Rate     string `json:"sample_rate"`
		Channels int    `json:"channels"`
	} `json:"streams"`
	Format struct {
		Name string `json:"format_name"`
	} `json:"format"`
}

func (t tools) compatible(ctx context.Context, path string) (bool, error) {
	output, err := audioCommand(ctx, t.FFprobe, "-v", "error", "-select_streams", "a",
		"-show_entries", "stream=codec_name,sample_rate,channels:format=format_name",
		"-of", "json", "-i", path).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, commandError("ffprobe", output, err)
	}
	var info audioInfo
	if err := json.Unmarshal(output, &info); err != nil {
		return false, fmt.Errorf("respuesta de ffprobe no valida: %w", err)
	}
	if len(info.Streams) != 1 {
		return false, errors.New("se requiere exactamente una pista de audio")
	}
	stream := info.Streams[0]
	return info.Format.Name == "wav" && stream.Codec == "pcm_s16le" &&
		stream.Rate == "44100" && stream.Channels == 2, nil
}

func commandError(name string, output []byte, err error) error {
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		detail = err.Error()
	}
	return fmt.Errorf("%s: %s", name, detail)
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// Resolve existing ancestors too, so symlinks cannot hide a nested output folder.
func directoryPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var suffix []string
	for {
		info, err := os.Stat(path)
		if err == nil {
			if !info.IsDir() {
				return "", fmt.Errorf("no es una carpeta: %s", path)
			}
			path, err = filepath.EvalSymlinks(path)
			if err != nil {
				return "", err
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				path = filepath.Join(path, suffix[i])
			}
			return path, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if _, linkErr := os.Lstat(path); linkErr == nil {
			return "", fmt.Errorf("enlace no accesible: %s", path)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", fmt.Errorf("no se pudo resolver la ruta: %s", path)
		}
		suffix = append(suffix, filepath.Base(path))
		path = parent
	}
}

func normalizeConfig(c config) (config, error) {
	if c.Mode != "copy" && c.Mode != "overwrite" {
		return c, errors.New("elige guardar copias o sobrescribir")
	}
	c.Source = strings.TrimSpace(c.Source)
	if c.Source == "" {
		return c, errors.New("selecciona la carpeta de origen")
	}
	var err error
	c.Source, err = directoryPath(c.Source)
	if err != nil {
		return c, fmt.Errorf("origen: %w", err)
	}
	if _, err := os.Stat(c.Source); err != nil {
		return c, fmt.Errorf("origen: %w", err)
	}
	if c.Mode == "overwrite" {
		c.Destination = ""
		return c, nil
	}
	c.Destination = strings.TrimSpace(c.Destination)
	if c.Destination == "" {
		c.Destination = filepath.Join(c.Source, "WAV-CDJ")
	}
	c.Destination, err = directoryPath(c.Destination)
	if err != nil {
		return c, fmt.Errorf("destino: %w", err)
	}
	if samePath(c.Source, c.Destination) {
		return c, errors.New("para usar la misma carpeta, elige sobrescribir originales")
	}
	return c, nil
}

func analyze(ctx context.Context, c config, t tools, progress func(string, summary)) (*plan, error) {
	return analyzeCached(ctx, c, t, nil, progress)
}

func analyzeCached(ctx context.Context, c config, t tools, previous *analysisCache, progress func(string, summary)) (*plan, error) {
	workers := runtime.NumCPU()
	if workers > 4 {
		workers = 4
	}
	return analyzeWithCache(ctx, c, t.compatible, workers, previous, progress)
}

type scanFile struct {
	path string
}

type scanResult struct {
	path       string
	job        job
	compatible bool
	existing   bool
	err        error
	source     *cachedAudio
	target     *cachedAudio
	targetPath string
}

func analyzeWithProbe(ctx context.Context, c config, probe func(context.Context, string) (bool, error), workers int, progress func(string, summary)) (*plan, error) {
	return analyzeWithCache(ctx, c, probe, workers, nil, progress)
}

func analyzeWithCache(ctx context.Context, c config, probe func(context.Context, string) (bool, error), workers int, previous *analysisCache, progress func(string, summary)) (*plan, error) {
	if previous != nil && !samePath(previous.Source, c.Source) {
		previous = nil
	}
	p := &plan{Config: c, Cache: &analysisCache{
		Source: c.Source, Sources: make(map[string]cachedAudio), Destinations: make(map[string]cachedAudio),
	}}
	var files []scanFile
	err := filepath.WalkDir(c.Source, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return fmt.Errorf("no se pudo recorrer [%s]: %w", path, walkErr)
		}
		if entry.IsDir() {
			if c.Destination != "" && samePath(path, c.Destination) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || !strings.EqualFold(filepath.Ext(path), ".wav") ||
			strings.HasPrefix(entry.Name(), ".wav-converter.") {
			return nil
		}
		files = append(files, scanFile{path: path})
		return nil
	})
	if err != nil {
		return p, err
	}
	if workers < 1 {
		workers = 1
	}
	if workers > len(files) {
		workers = len(files)
	}
	work := make(chan scanFile)
	results := make(chan scanResult)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for file := range work {
				result := inspectFile(ctx, c, file, probe, previous)
				select {
				case results <- result:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer close(work)
		for _, file := range files {
			select {
			case work <- file:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	for result := range results {
		p.Summary.Detected++
		if result.source != nil {
			p.Cache.Sources[result.path] = *result.source
		}
		if result.target != nil {
			p.Cache.Destinations[result.targetPath] = *result.target
		}
		switch {
		case result.err != nil:
			p.Summary.Errors++
			p.Issues = append(p.Issues, issue{Path: result.path, Message: result.err.Error()})
		case result.compatible:
			p.Summary.Compatible++
		case result.existing:
			p.Summary.Existing++
		default:
			p.Summary.Convertible++
			p.Jobs = append(p.Jobs, result.job)
		}
		progress(result.path, p.Summary)
	}
	sort.Slice(p.Jobs, func(i, j int) bool { return p.Jobs[i].Source < p.Jobs[j].Source })
	sort.Slice(p.Issues, func(i, j int) bool { return p.Issues[i].Path < p.Issues[j].Path })
	return p, ctx.Err()
}

func inspectAudio(ctx context.Context, path string, info os.FileInfo, cache map[string]cachedAudio, probe func(context.Context, string) (bool, error)) (*cachedAudio, error) {
	if old, ok := cache[path]; ok && old.Info.Mode() == info.Mode() && sameFileSnapshot(old.Info, info) {
		return &cachedAudio{Info: info, Compatible: old.Compatible}, nil
	}
	compatible, err := probe(ctx, path)
	if err != nil {
		return nil, err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !after.Mode().IsRegular() || after.Mode() != info.Mode() || !sameFileSnapshot(info, after) {
		return nil, errors.New("el archivo ha cambiado durante el analisis")
	}
	return &cachedAudio{Info: after, Compatible: compatible}, nil
}

func inspectFile(ctx context.Context, c config, file scanFile, probe func(context.Context, string) (bool, error), previous *analysisCache) scanResult {
	result := scanResult{path: file.path}
	info, err := os.Lstat(file.path)
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("no es un archivo regular")
	}
	if err == nil {
		var sources map[string]cachedAudio
		if previous != nil {
			sources = previous.Sources
		}
		result.source, err = inspectAudio(ctx, file.path, info, sources, probe)
		if err == nil {
			result.compatible = result.source.Compatible
		}
	}
	if err != nil || result.compatible {
		result.err = err
		return result
	}
	target := file.path
	if c.Mode == "copy" {
		relative, err := filepath.Rel(c.Source, file.path)
		if err != nil {
			result.err = err
			return result
		}
		target = filepath.Join(c.Destination, relative)
		existing, statErr := os.Lstat(target)
		if statErr == nil {
			var valid bool
			if existing.Mode().IsRegular() {
				var destinations map[string]cachedAudio
				if previous != nil {
					destinations = previous.Destinations
				}
				result.targetPath = target
				result.target, err = inspectAudio(ctx, target, existing, destinations, probe)
				if err == nil {
					valid = result.target.Compatible
				}
			}
			if err == nil && valid && !existing.ModTime().Before(info.ModTime()) {
				result.existing = true
				return result
			}
			if ctx.Err() != nil {
				result.err = ctx.Err()
			} else {
				result.err = fmt.Errorf("el destino ya existe y no es una conversion compatible mas reciente: %s", target)
			}
			return result
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			result.err = statErr
			return result
		}
	}
	result.job = job{Source: file.path, Target: target, Size: info.Size(), Modified: info.ModTime()}
	return result
}

func unchanged(j job) error {
	info, err := os.Lstat(j.Source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != j.Size || !info.ModTime().Equal(j.Modified) {
		return errors.New("el original ha cambiado desde el analisis; vuelve a analizar")
	}
	return nil
}

func (t tools) convert(ctx context.Context, j job, overwrite bool) (result error) {
	if err := unchanged(j); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(j.Target), 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(j.Target), ".wav-converter.*.wav")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer func() {
		if err := os.Remove(temporary); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, fmt.Errorf("%w [%s]: %w", errTemporaryCleanup, temporary, err))
		}
	}()
	if err := file.Close(); err != nil {
		return err
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-xerror", "-nostdin", "-y",
		"-i", j.Source, "-map", "0:a:0", "-vn", "-ac", "2",
		"-af", "aresample=44100:osf=s16:dither_method=triangular",
		"-c:a", "pcm_s16le", "-rf64", "auto", "-f", "wav", temporary}
	if output, err := audioCommand(ctx, t.FFmpeg, args...).CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return commandError("ffmpeg", output, err)
	}
	valid, err := t.compatible(ctx, temporary)
	if err != nil {
		return err
	}
	if !valid {
		return errors.New("el resultado no tiene el formato solicitado")
	}
	output, err := audioCommand(ctx, t.FFmpeg, "-hide_banner", "-loglevel", "error",
		"-xerror", "-nostdin", "-i", temporary, "-map", "0:a:0", "-f", "null", "-").CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return commandError("verificacion de audio", output, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unchanged(j); err != nil {
		return err
	}
	return publish(temporary, j.Target, overwrite)
}

func logLine(file *os.File, message string) error {
	message = strings.NewReplacer("\r", " ", "\n", " ").Replace(message)
	_, err := fmt.Fprintf(file, "%s %s\n", time.Now().Format(time.RFC3339), message)
	return err
}

func locateTools(root string) (tools, error) {
	platform := runtime.GOOS + "-" + runtime.GOARCH
	switch platform {
	case "windows-amd64":
		platform = "windows-x64"
	case "linux-amd64":
		platform = "linux-x64"
	case "darwin-amd64":
		platform = "macos-x64"
	case "darwin-arm64":
		platform = "macos-arm64"
	default:
		return tools{}, fmt.Errorf("sistema no soportado: %s", platform)
	}
	resolve := func(name string) (string, error) {
		filename := name
		if runtime.GOOS == "windows" {
			filename += ".exe"
		}
		path := filepath.Join(root, "bin", platform, filename)
		info, err := os.Stat(path)
		if err == nil {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("no es un ejecutable: %s", path)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
				return "", fmt.Errorf("sin permiso de ejecucion: %s; consulta README.md (chmod +x)", path)
			}
			return path, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
		return "", fmt.Errorf("falta %s; conserva la carpeta bin junto a la aplicacion", filename)
	}
	ffmpeg, err := resolve("ffmpeg")
	if err != nil {
		return tools{}, err
	}
	ffprobe, err := resolve("ffprobe")
	return tools{FFmpeg: ffmpeg, FFprobe: ffprobe}, err
}

func runVersion(ctx context.Context, t tools) error {
	for _, path := range []string{t.FFmpeg, t.FFprobe} {
		command := audioCommand(ctx, path, "-version")
		var output bytes.Buffer
		command.Stderr = &output
		if err := command.Run(); err != nil {
			return commandError(filepath.Base(path), output.Bytes(), err)
		}
	}
	return nil
}
