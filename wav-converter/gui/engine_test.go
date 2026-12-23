package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testTools(t *testing.T) tools {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	result, err := locateTools(root)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func writeWAV(t *testing.T, path string, bits, rate, channels int, malformed bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	block := channels * bits / 8
	data := make([]byte, 480*block)
	if malformed {
		data = append(data, 0)
	}
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	put := func(value any) {
		if err := binary.Write(&wav, binary.LittleEndian, value); err != nil {
			t.Fatal(err)
		}
	}
	put(uint32(36 + len(data)))
	wav.WriteString("WAVEfmt ")
	put(uint32(16))
	put(uint16(1))
	put(uint16(channels))
	put(uint32(rate))
	put(uint32(rate * block))
	put(uint16(block))
	put(uint16(bits))
	wav.WriteString("data")
	put(uint32(len(data)))
	wav.Write(data)
	if err := os.WriteFile(path, wav.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func waitPhase(t *testing.T, a *application) state {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		result := a.snapshot()
		if !active(result.Phase) {
			return result
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.close()
	t.Fatal("la operacion no termino a tiempo")
	return state{}
}

func TestCopiesAndRepeatedAnalysis(t *testing.T) {
	root := filepath.Join(t.TempDir(), "M\u00fasica [sets]")
	original := filepath.Join(root, "album", "TRACK.WAV")
	compatible := filepath.Join(root, "compatible.wav")
	writeWAV(t, original, 24, 48000, 1, false)
	writeWAV(t, compatible, 16, 44100, 2, false)
	if err := os.WriteFile(filepath.Join(root, "broken.wav"), []byte("not audio"), 0644); err != nil {
		t.Fatal(err)
	}
	before := readBytes(t, original)
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	if err := a.startAnalysis(config{Source: root, Mode: "copy"}); err != nil {
		t.Fatal(err)
	}
	s := waitPhase(t, a)
	if s.Phase != "ready" || s.Summary != (summary{Detected: 3, Convertible: 1, Compatible: 1, Errors: 1}) {
		t.Fatalf("analisis inesperado: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(root, "WAV-CDJ")); !os.IsNotExist(err) {
		t.Fatal("el analisis creo el destino")
	}
	if err := a.startConversion("stale-plan"); err == nil {
		t.Fatal("se acepto una confirmacion obsoleta")
	}
	if err := a.startConversion(s.PlanID); err != nil {
		t.Fatal(err)
	}
	s = waitPhase(t, a)
	if s.Phase != "done" || s.Converted != 1 || s.Summary.Errors != 1 {
		t.Fatalf("conversion inesperada: %+v", s)
	}
	if !bytes.Equal(before, readBytes(t, original)) {
		t.Fatal("se modifico el original en modo copias")
	}
	target := filepath.Join(root, "WAV-CDJ", "album", "TRACK.WAV")
	valid, err := a.tools.compatible(context.Background(), target)
	if err != nil || !valid {
		t.Fatalf("salida no compatible: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "WAV-CDJ", "compatible.wav")); !os.IsNotExist(err) {
		t.Fatal("se copio un archivo compatible")
	}
	if !strings.Contains(string(readBytes(t, s.LogPath)), "broken.wav") {
		t.Fatal("no se registro el error")
	}
	if err := a.startAnalysis(config{Source: root, Mode: "copy"}); err != nil {
		t.Fatal(err)
	}
	s = waitPhase(t, a)
	if s.Summary != (summary{Detected: 3, Compatible: 1, Existing: 1, Errors: 1}) {
		t.Fatalf("la segunda pasada no omitio la conversion: %+v", s)
	}
}

func TestConversionRequiresPendingFiles(t *testing.T) {
	root := t.TempDir()
	writeWAV(t, filepath.Join(root, "compatible.wav"), 16, 44100, 2, false)
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	if err := a.startAnalysis(config{Source: root, Mode: "copy"}); err != nil {
		t.Fatal(err)
	}
	analyzed := waitPhase(t, a)
	if analyzed.Phase != "ready" || analyzed.Summary != (summary{Detected: 1, Compatible: 1}) {
		t.Fatalf("analisis inesperado: %+v", analyzed)
	}
	if err := a.startConversion(analyzed.PlanID); err == nil {
		t.Fatal("se inicio una conversion sin archivos pendientes")
	}
	if got := a.snapshot(); got.Phase != "ready" {
		t.Fatalf("la aplicacion salio del estado listo: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(root, "WAV-CDJ")); !os.IsNotExist(err) {
		t.Fatal("se creo el destino sin archivos pendientes")
	}
}

func TestOverwriteFailureAndChangedSource(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, "a-malformed.wav")
	good := filepath.Join(root, "z-good.wav")
	writeWAV(t, bad, 24, 48000, 1, true)
	writeWAV(t, good, 24, 48000, 1, false)
	before := readBytes(t, bad)
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	if err := a.startAnalysis(config{Source: root, Mode: "overwrite"}); err != nil {
		t.Fatal(err)
	}
	s := waitPhase(t, a)
	if s.Summary.Convertible != 2 {
		t.Fatalf("no se detectaron ambos archivos: %+v", s)
	}
	if err := a.startConversion(s.PlanID); err != nil {
		t.Fatal(err)
	}
	s = waitPhase(t, a)
	if s.Phase != "done" || s.Converted != 1 || s.Summary.Errors != 1 || s.Processed != 2 {
		t.Fatalf("no se continuo tras el fallo: %+v", s)
	}
	if !bytes.Equal(before, readBytes(t, bad)) {
		t.Fatal("se perdio el original cuya conversion fallo")
	}
	if valid, err := a.tools.compatible(context.Background(), good); err != nil || !valid {
		t.Fatalf("no se sustituyo el archivo valido: %v", err)
	}
	if err := a.startRefresh(config{Source: root, Mode: "overwrite"}); err != nil {
		t.Fatal(err)
	}
	refreshed := waitPhase(t, a)
	if refreshed.Phase != "ready" || refreshed.Summary != (summary{Detected: 2, Compatible: 1, Errors: 1}) ||
		len(refreshed.Issues) != 1 || refreshed.Issues[0].Path != bad {
		t.Fatalf("se perdio el error de conversion al actualizar: %+v", refreshed)
	}
	if err := a.startRefresh(config{Source: t.TempDir(), Mode: "overwrite"}); err == nil {
		t.Fatal("se acepto actualizar un origen distinto")
	}
	matches, err := filepath.Glob(filepath.Join(root, ".wav-converter.*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("quedaron temporales: %v %v", matches, err)
	}
	c, err := normalizeConfig(config{Source: root, Mode: "overwrite"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := analyze(context.Background(), c, a.tools, func(string, summary) {})
	if err != nil || len(p.Jobs) != 1 {
		t.Fatalf("analisis inesperado: %v", err)
	}
	changed := append(readBytes(t, bad), 0)
	if err := os.WriteFile(bad, changed, 0644); err != nil {
		t.Fatal(err)
	}
	if err := a.tools.convert(context.Background(), p.Jobs[0], true); err == nil {
		t.Fatal("se convirtio un original modificado despues del analisis")
	}
	if !bytes.Equal(changed, readBytes(t, bad)) {
		t.Fatal("se sustituyo el original modificado")
	}
}

func TestPublishDoesNotClobberAndCancellationCleansUp(t *testing.T) {
	root := t.TempDir()
	temporary, target := filepath.Join(root, "temporary"), filepath.Join(root, "target")
	for path, content := range map[string]string{temporary: "new", target: "original"} {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := publish(temporary, target, false); err == nil {
		t.Fatal("se sobrescribio un destino existente")
	}
	if string(readBytes(t, target)) != "original" {
		t.Fatal("se modifico el destino existente")
	}
	source := filepath.Join(root, "track.wav")
	writeWAV(t, source, 24, 48000, 1, false)
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = testTools(t).convert(ctx, job{Source: source, Target: source, Size: info.Size(), Modified: info.ModTime()}, true)
	if err == nil {
		t.Fatal("se ignoro la cancelacion")
	}
	matches, _ := filepath.Glob(filepath.Join(root, ".wav-converter.*"))
	if len(matches) != 0 {
		t.Fatalf("quedaron temporales tras cancelar: %v", matches)
	}
}

func TestFastConversionContinuesAfterFileFailure(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"good-a.wav", "good-b.wav", "bad.wav"} {
		writeWAV(t, filepath.Join(root, name), 24, 48000, 1, name == "bad.wav")
	}
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	if err := a.startAnalysis(config{Source: root, Mode: "copy"}); err != nil {
		t.Fatal(err)
	}
	analyzed := waitPhase(t, a)
	if analyzed.Summary.Convertible != 3 {
		t.Fatalf("analisis inesperado: %+v", analyzed)
	}
	if err := a.startConversionWithWorkers(analyzed.PlanID, 2); err != nil {
		t.Fatal(err)
	}
	result := waitPhase(t, a)
	if result.Phase != "done" || result.Converted != 2 || result.Processed != 3 ||
		result.Summary.Errors != 1 || len(result.Issues) != 1 {
		t.Fatalf("conversion rapida inesperada: %+v", result)
	}
	for _, name := range []string{"good-a.wav", "good-b.wav"} {
		valid, err := a.tools.compatible(context.Background(), filepath.Join(root, "WAV-CDJ", name))
		if err != nil || !valid {
			t.Fatalf("salida no valida %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "WAV-CDJ", "bad.wav")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("se publico una salida fallida: %v", err)
	}
	log := string(readBytes(t, result.LogPath))
	if !strings.Contains(log, "bad.wav") || !strings.Contains(log, "good-a.wav") ||
		!strings.Contains(log, "good-b.wav") {
		t.Fatalf("registro incompleto: %s", log)
	}
}

func TestConcurrentConversionBoundsAndCancellation(t *testing.T) {
	root := t.TempDir()
	p := &plan{Config: config{Source: root, Mode: "overwrite"}, Summary: summary{Convertible: 4}}
	for i := 0; i < 4; i++ {
		path := filepath.Join(root, fmt.Sprintf("%d.wav", i))
		p.Jobs = append(p.Jobs, job{Source: path, Target: path})
	}
	a := newApplication(tools{})
	a.state.Summary = p.Summary
	started := make(chan string, 4)
	var mu sync.Mutex
	current, maximum := 0, 0
	convert := func(ctx context.Context, j job, _ bool) error {
		mu.Lock()
		current++
		if current > maximum {
			maximum = current
		}
		mu.Unlock()
		defer func() { mu.Lock(); current--; mu.Unlock() }()
		started <- j.Source
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.convertPlanWithWorkers(ctx, p, 2, convert) }()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("no arrancaron dos conversiones")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("no se propago la cancelacion: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no terminaron las conversiones canceladas")
	}
	mu.Lock()
	gotMaximum := maximum
	mu.Unlock()
	if gotMaximum != 2 || len(started) != 0 || a.snapshot().Processed != 0 {
		t.Fatalf("concurrencia o cancelacion inesperada: max=%d pendientes=%d estado=%+v", gotMaximum, len(started), a.snapshot())
	}
	if !strings.Contains(string(readBytes(t, a.snapshot().LogPath)), "CANCELADO") {
		t.Fatal("no se registro la cancelacion")
	}
}

func TestConcurrentCancellationKeepsCompletedResults(t *testing.T) {
	root := t.TempDir()
	p := &plan{Config: config{Source: root, Mode: "overwrite"}, Summary: summary{Convertible: 3}}
	for i := 0; i < 3; i++ {
		path := filepath.Join(root, fmt.Sprintf("%d.wav", i))
		p.Jobs = append(p.Jobs, job{Source: path, Target: path})
	}
	a := newApplication(tools{})
	a.state.Summary = p.Summary
	started := make(chan string, 3)
	finish := make(chan struct{})
	convert := func(ctx context.Context, j job, _ bool) error {
		started <- j.Source
		if strings.HasSuffix(j.Source, "0.wav") {
			<-finish
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.convertPlanWithWorkers(ctx, p, 2, convert) }()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(finish)
			t.Fatal("no arrancaron dos conversiones")
		}
	}
	close(finish)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no se continuo tras la primera conversion")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("no se propago la cancelacion: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no terminaron las conversiones canceladas")
	}
	result := a.snapshot()
	if result.Processed != 1 || result.Converted != 1 || result.Summary.Errors != 0 {
		t.Fatalf("no se conservaron los resultados completados: %+v", result)
	}
	log := string(readBytes(t, result.LogPath))
	if !strings.Contains(log, "OK [") || !strings.Contains(log, "CANCELADO") {
		t.Fatalf("registro incompleto: %s", log)
	}
}

func TestConcurrentConversionStopsOnTemporaryCleanupFailure(t *testing.T) {
	root := t.TempDir()
	p := &plan{Config: config{Source: root, Mode: "overwrite"}, Summary: summary{Convertible: 3}}
	for i := 0; i < 3; i++ {
		path := filepath.Join(root, fmt.Sprintf("%d.wav", i))
		p.Jobs = append(p.Jobs, job{Source: path, Target: path})
	}
	a := newApplication(tools{})
	a.state.Summary = p.Summary
	started := make(chan string, 3)
	fail := make(chan struct{})
	convert := func(ctx context.Context, j job, _ bool) error {
		started <- j.Source
		if strings.HasSuffix(j.Source, "0.wav") {
			<-fail
			return errTemporaryCleanup
		}
		<-ctx.Done()
		return ctx.Err()
	}
	done := make(chan error, 1)
	go func() { done <- a.convertPlanWithWorkers(context.Background(), p, 2, convert) }()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(fail)
			t.Fatal("no arrancaron dos conversiones")
		}
	}
	close(fail)
	select {
	case err := <-done:
		if !errors.Is(err, errTemporaryCleanup) {
			t.Fatalf("no se notifico el error grave: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no se detuvo la conversion tras el error grave")
	}
	result := a.snapshot()
	if len(started) != 0 || result.Processed != 1 || result.Summary.Errors != 1 {
		t.Fatalf("se continuaron trabajos tras el error grave: %+v", result)
	}
	if !strings.Contains(string(readBytes(t, result.LogPath)), errTemporaryCleanup.Error()) {
		t.Fatal("no se registro el error grave")
	}
}

func TestFoldersAndHTTPConfirmation(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "USB [music]")
	if err := os.Mkdir(child, 0755); err != nil {
		t.Fatal(err)
	}
	a := newApplication(tools{})
	handler := apiHandler(a, "test-token", "127.0.0.1:1234", func() {})
	request := func(method, path, body, token, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:1234"+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/state", "/api/folders", "/api/filesystem?path=%2F"} {
		if got := request("GET", path, "", "", "").Code; got != http.StatusUnauthorized {
			t.Fatalf("se permitio acceso sin sesion: %d", got)
		}
	}
	w := request("POST", "/api/pick-folder", `{"target":"invalid"}`, "test-token", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("se permitio un objetivo nativo invalido: %d %s", w.Code, w.Body)
	}
	if got := request("POST", "/api/cancel", "{}", "test-token", "https://example.invalid").Code; got != http.StatusForbidden {
		t.Fatalf("se permitio un origen externo: %d", got)
	}
	w = request("GET", "/api/state", "", "test-token", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"issues":[]`) {
		t.Fatalf("estado inicial no valido: %s", w.Body)
	}
	w = request("POST", "/api/convert", `{"planId":"x","confirm":false}`, "test-token", "")
	if w.Code != http.StatusBadRequest || a.snapshot().Phase != "idle" {
		t.Fatal("se convirtio sin confirmacion")
	}
	w = request("POST", "/api/convert", `{"planId":"x","confirm":true}`, "test-token", "")
	if w.Code != http.StatusBadRequest {
		t.Fatal("se convirtio sin un analisis valido")
	}
	w = request("POST", "/api/convert", `{"planId":"x","confirm":true,"workers":3}`, "test-token", "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "una o dos") {
		t.Fatal("se permitio un nivel de concurrencia no valido")
	}
	w = request("POST", "/api/cleanup/delete", `{"cleanupId":"x","confirm":false}`, "test-token", "")
	if w.Code != http.StatusBadRequest || a.snapshot().Phase != "idle" {
		t.Fatal("se permitio eliminar sin confirmacion")
	}
	listing, err := listFolders(root)
	if err != nil || len(listing.Folders) != 1 || listing.Folders[0].Path != child {
		t.Fatalf("selector de carpetas incorrecto: %+v %v", listing, err)
	}
	filesystem, err := filesystemForPath(root)
	if err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/api/filesystem?path="+url.QueryEscape(root), "", "test-token", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"fileSystem":"`+filesystem+`"`) {
		t.Fatalf("sistema de archivos incorrecto: %d %s", w.Code, w.Body)
	}
	missing := filepath.Join(root, "new", "output")
	c, err := normalizeConfig(config{Source: child, Destination: root, Mode: "copy"})
	if err != nil || !samePath(c.Destination, root) {
		t.Fatalf("no se permitio un destino ancestro: %v", err)
	}
	c, err = normalizeConfig(config{Source: root, Destination: missing, Mode: "copy"})
	if err != nil || c.Destination != missing {
		t.Fatalf("no se permitio una carpeta nueva: %v", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("se creo el destino antes de confirmar")
	}
	if _, err := normalizeConfig(config{Source: root, Destination: root, Mode: "copy"}); err == nil {
		t.Fatal("se permitio copiar encima del origen")
	}
}

func TestCancelAllowsAnotherAnalysis(t *testing.T) {
	a := newApplication(tools{})
	t.Cleanup(a.close)
	handler := apiHandler(a, "test-token", "127.0.0.1:1234", func() {})
	request := httptest.NewRequest("POST", "http://127.0.0.1:1234/api/cancel", strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("no se pudo cancelar: %d", response.Code)
	}
	if err := a.startAnalysis(config{Source: t.TempDir(), Mode: "copy"}); err != nil {
		t.Fatalf("no se pudo analizar despues de cancelar: %v", err)
	}
	if s := waitPhase(t, a); s.Phase != "ready" {
		t.Fatalf("la sesion no se puede reutilizar: %+v", s)
	}
}

func TestNativeFolderPickerCapabilitySurvivesAnalysis(t *testing.T) {
	a := newApplication(tools{})
	if a.snapshot().NativeFolderPicker != nativeFolderPickerAvailable() {
		t.Fatal("la capacidad inicial del selector no coincide con la plataforma")
	}
	if err := a.startAnalysis(config{Source: t.TempDir(), Mode: "copy"}); err != nil {
		t.Fatal(err)
	}
	if s := waitPhase(t, a); s.NativeFolderPicker != nativeFolderPickerAvailable() {
		t.Fatalf("se perdio la capacidad del selector: %+v", s)
	}
	a.close()
}

func TestConcurrentAnalysisBoundsResultsAndCancellation(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 12; i++ {
		writeWAV(t, filepath.Join(root, fmt.Sprintf("%02d.wav", i)), 24, 48000, 1, false)
	}
	c, err := normalizeConfig(config{Source: root, Mode: "overwrite"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	current, maximum := 0, 0
	probe := func(ctx context.Context, path string) (bool, error) {
		mu.Lock()
		current++
		if current > maximum {
			maximum = current
		}
		mu.Unlock()
		defer func() { mu.Lock(); current--; mu.Unlock() }()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(30 * time.Millisecond):
		}
		switch filepath.Base(path) {
		case "00.wav":
			return true, nil
		case "01.wav":
			return false, errors.New("archivo ilegible")
		default:
			return false, nil
		}
	}
	var progress []summary
	p, err := analyzeWithProbe(context.Background(), c, probe, 3, func(_ string, s summary) {
		progress = append(progress, s)
	})
	if err != nil {
		t.Fatal(err)
	}
	if maximum != 3 {
		t.Fatalf("concurrencia observada = %d, esperada = 3", maximum)
	}
	if p.Summary != (summary{Detected: 12, Convertible: 10, Compatible: 1, Errors: 1}) || len(progress) != 12 {
		t.Fatalf("recuento incorrecto: %+v; progreso=%d", p.Summary, len(progress))
	}
	for i, s := range progress {
		if s.Detected != i+1 {
			t.Fatalf("progreso no monotono: %+v", progress)
		}
	}
	for i := 1; i < len(p.Jobs); i++ {
		if p.Jobs[i-1].Source > p.Jobs[i].Source {
			t.Fatal("el orden de conversion cambio")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 3)
	var stopped sync.WaitGroup
	blocked := func(ctx context.Context, path string) (bool, error) {
		stopped.Add(1)
		defer stopped.Done()
		started <- struct{}{}
		<-ctx.Done()
		return false, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, err := analyzeWithProbe(ctx, c, blocked, 3, func(string, summary) {})
		done <- err
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("los procesos de analisis no arrancaron")
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelacion no propagada: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("el analisis no respondio a la cancelacion")
	}
	stopped.Wait()
}

func TestCleanupRequiresReviewAndSkipsChangedOrReadableFiles(t *testing.T) {
	root := t.TempDir()
	damaged := filepath.Join(root, "empty", "child", "damaged.wav")
	changed := filepath.Join(root, "changed.wav")
	readable := filepath.Join(root, "readable.wav")
	if err := os.MkdirAll(filepath.Dir(damaged), 0755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{damaged, changed} {
		if err := os.WriteFile(path, []byte("not audio"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	writeWAV(t, readable, 24, 48000, 1, false)
	before := readBytes(t, readable)
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	a.state = state{
		Phase: "done", Config: config{Source: root, Mode: "overwrite"},
		Issues: []issue{{Path: damaged}, {Path: changed}, {Path: readable}},
	}
	if err := a.startCleanup("no-review"); err == nil {
		t.Fatal("se permitio eliminar sin revision")
	}
	if err := a.startCleanupCheck(); err != nil {
		t.Fatal(err)
	}
	s := waitPhase(t, a)
	if len(s.CleanupFiles) != 2 || len(s.CleanupWarnings) != 1 || s.CleanupID == "" {
		t.Fatalf("candidatos o avisos inesperados: %+v", s)
	}
	if _, err := os.Stat(damaged); err != nil {
		t.Fatal("se elimino un archivo antes de confirmar", err)
	}
	if err := a.startCleanup("stale"); err == nil {
		t.Fatal("se acepto una revision obsoleta")
	}
	if err := os.WriteFile(changed, []byte("changed since review"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := a.startCleanup(s.CleanupID); err != nil {
		t.Fatal(err)
	}
	s = waitPhase(t, a)
	if s.Phase != "cleaned" || s.CleanupDeleted != 1 || s.CleanupFolders != 2 || len(s.CleanupWarnings) != 2 {
		t.Fatalf("resultado de eliminacion inesperado: %+v", s)
	}
	if _, err := os.Stat(damaged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("el archivo danado sigue presente: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "empty")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no se eliminaron las carpetas vacias: %v", err)
	}
	if string(readBytes(t, changed)) != "changed since review" || !bytes.Equal(before, readBytes(t, readable)) {
		t.Fatal("se elimino o modifico un archivo no confirmado")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("se elimino el origen", err)
	}
	log := string(readBytes(t, s.LogPath))
	if !strings.Contains(log, "ARCHIVO ELIMINADO") || !strings.Contains(log, "ha cambiado") {
		t.Fatalf("registro de limpieza incompleto: %s", log)
	}
}

func TestIncrementalAnalysisTracksChangesAndDestinations(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "track.wav")
	out := filepath.Join(root, "output", "track.wav")
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{src: "source", out: "valid-output"} {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(out, future, future); err != nil {
		t.Fatal(err)
	}
	c := config{Source: root, Destination: filepath.Dir(out), Mode: "copy"}
	counts := make(map[string]int)
	var mu sync.Mutex
	probe := func(_ context.Context, path string) (bool, error) {
		mu.Lock()
		counts[path]++
		mu.Unlock()
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if string(data) == "error" {
			return false, errors.New("temporary error")
		}
		return strings.HasPrefix(string(data), "valid"), nil
	}
	scan := func(c config, cache *analysisCache) *plan {
		t.Helper()
		p, err := analyzeWithCache(context.Background(), c, probe, 2, cache, func(string, summary) {})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := scan(c, nil)
	if p.Summary != (summary{Detected: 1, Existing: 1}) {
		t.Fatal(p.Summary)
	}
	p = scan(c, p.Cache)
	if counts[src] != 1 || counts[out] != 1 {
		t.Fatalf("se volvieron a analizar archivos sin cambios: %v", counts)
	}
	if err := os.WriteFile(out, []byte("invalid-output"), 0644); err != nil {
		t.Fatal(err)
	}
	p = scan(c, p.Cache)
	if p.Summary.Errors != 1 || counts[src] != 1 || counts[out] != 2 {
		t.Fatalf("no se detecto el destino modificado: %+v %v", p.Summary, counts)
	}
	newFile := filepath.Join(root, "new.wav")
	if err := os.WriteFile(newFile, []byte("error"), 0644); err != nil {
		t.Fatal(err)
	}
	p = scan(c, p.Cache)
	p = scan(c, p.Cache)
	if counts[newFile] != 2 {
		t.Fatalf("no se reintento el error transitorio: %v", counts)
	}
	if err := os.Remove(newFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("valid-changed-source"), 0644); err != nil {
		t.Fatal(err)
	}
	p = scan(c, p.Cache)
	if p.Summary != (summary{Detected: 1, Compatible: 1}) || counts[src] != 2 {
		t.Fatalf("no se reflejaron cambios de origen: %+v %v", p.Summary, counts)
	}
	c.Mode, c.Destination = "overwrite", ""
	p = scan(c, p.Cache)
	if p.Summary != (summary{Detected: 2, Compatible: 1, Convertible: 1}) {
		t.Fatalf("el destino anterior debe incluirse como origen: %+v", p.Summary)
	}
	other := t.TempDir()
	otherFile := filepath.Join(other, "other.wav")
	if err := os.WriteFile(otherFile, []byte("valid"), 0644); err != nil {
		t.Fatal(err)
	}
	p = scan(config{Source: other, Mode: "overwrite"}, p.Cache)
	if counts[otherFile] != 1 || p.Summary.Compatible != 1 {
		t.Fatalf("no se analizo el nuevo origen: %+v %v", p.Summary, counts)
	}
	scan(c, nil)
	if counts[src] != 3 {
		t.Fatalf("el analisis completo reutilizo la cache: %v", counts)
	}
}

func TestReadOnlyExternalFilesystemAnalysis(t *testing.T) {
	root := os.Getenv("WAV_CONVERTER_TEST_READONLY_DIR")
	if root == "" {
		t.Skip("define WAV_CONVERTER_TEST_READONLY_DIR con WAV validos para probar un sistema de archivos externo")
	}
	c, err := normalizeConfig(config{Source: root, Mode: "overwrite"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	probes := 0
	probe := func(context.Context, string) (bool, error) {
		mu.Lock()
		probes++
		mu.Unlock()
		return true, nil
	}
	first, err := analyzeWithCache(context.Background(), c, probe, 4, nil, func(string, summary) {})
	if err != nil {
		t.Fatal(err)
	}
	if first.Summary.Detected == 0 || first.Summary.Errors != 0 || first.Summary.Compatible != first.Summary.Detected {
		t.Fatalf("analisis inicial: %+v; errores: %+v", first.Summary, first.Issues)
	}
	second, err := analyzeWithCache(context.Background(), c, probe, 4, first.Cache, func(string, summary) {})
	if err != nil {
		t.Fatal(err)
	}
	if second.Summary != first.Summary || probes != first.Summary.Detected {
		t.Fatalf("actualizacion: %+v; sondeos: %d", second.Summary, probes)
	}
	actual, err := analyze(context.Background(), c, testTools(t), func(string, summary) {})
	if err != nil || actual.Summary.Errors != 0 || actual.Summary.Detected != first.Summary.Detected {
		t.Fatalf("analisis con ffprobe: %+v; error: %v; detalles: %+v", actual.Summary, err, actual.Issues)
	}
}

func TestCleanupRefreshesActualRemainingFiles(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, "bad", "damaged.wav")
	good := filepath.Join(root, "good.wav")
	writeWAV(t, good, 24, 48000, 1, false)
	if err := os.MkdirAll(filepath.Dir(bad), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("not audio"), 0644); err != nil {
		t.Fatal(err)
	}
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	if err := a.startAnalysis(config{Source: root, Mode: "overwrite"}); err != nil {
		t.Fatal(err)
	}
	initial := waitPhase(t, a)
	if initial.Summary != (summary{Detected: 2, Convertible: 1, Errors: 1}) {
		t.Fatal(initial.Summary)
	}
	if err := a.startCleanupCheck(); err != nil {
		t.Fatal(err)
	}
	checked := waitPhase(t, a)
	if len(checked.CleanupFiles) != 1 {
		t.Fatal(checked)
	}
	if err := a.startCleanup(checked.CleanupID); err != nil {
		t.Fatal(err)
	}
	result := waitPhase(t, a)
	if result.Phase != "ready" || result.Summary != (summary{Detected: 1, Convertible: 1}) ||
		result.CleanupDeleted != 1 || result.PlanID == "" || result.PlanID == initial.PlanID {
		t.Fatalf("actualizacion inesperada: %+v", result)
	}
	if err := a.startConversion(initial.PlanID); err == nil {
		t.Fatal("se acepto el plan anterior a la limpieza")
	}
}

func TestCleanupKeepsNonEmptyFoldersAndNeverFollowsLinks(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "nonempty")
	bad := filepath.Join(dir, "bad.wav")
	writeWAV(t, filepath.Join(dir, "keep.wav"), 16, 44100, 2, false)
	if err := os.WriteFile(bad, []byte("not audio"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := safeSourceFile(root, bad)
	if err != nil {
		t.Fatal(err)
	}
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	if err := a.removeCandidates(context.Background(), root, []cleanupCandidate{{Path: bad, Info: info}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.wav")); err != nil {
		t.Fatal("se elimino una carpeta no vacia", err)
	}
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.wav")
	if err := os.WriteFile(outsideFile, []byte("not audio"), 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Logf("enlace simbolico no disponible: %v", err)
		return
	}
	if _, err := safeSourceFile(root, filepath.Join(link, "outside.wav")); err == nil {
		t.Fatal("se permitio un enlace fuera del origen")
	}
	if _, err := safeSourceFile(root, outsideFile); err == nil {
		t.Fatal("se permitio un archivo fuera del origen")
	}
	if _, err := safeSourceFile(link, filepath.Join(link, "outside.wav")); err == nil {
		t.Fatal("se permitio un origen que se convirtio en un enlace")
	}
}

func TestBatch202RealConversions(t *testing.T) {
	if os.Getenv("WAV_CONVERTER_BATCH") != "1" {
		t.Skip("WAV_CONVERTER_BATCH=1 ejecuta 202 conversiones reales adicionales")
	}
	root := t.TempDir()
	for index := 0; index < 202; index++ {
		writeWAV(t, filepath.Join(root, fmt.Sprint(index%7), fmt.Sprintf("%03d.wav", index)), 24, 48000, 1, false)
	}
	a := newApplication(testTools(t))
	t.Cleanup(a.close)
	c, err := normalizeConfig(config{Source: root, Mode: "copy"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := analyze(context.Background(), c, a.tools, func(string, summary) {})
	if err != nil || p.Summary.Convertible != 202 {
		t.Fatalf("lote incompleto: %+v %v", p.Summary, err)
	}
	a.state = state{Phase: "converting", Config: c, Summary: p.Summary}
	if err := a.convertPlan(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if s := a.snapshot(); s.Converted != 202 || s.Summary.Errors != 0 {
		t.Fatalf("no se convirtio el lote completo: %+v", s)
	}
	repeated, err := analyze(context.Background(), c, a.tools, func(string, summary) {})
	if err != nil || repeated.Summary.Existing != 202 || len(repeated.Jobs) != 0 {
		t.Fatalf("se repitieron conversiones: %+v %v", repeated.Summary, err)
	}
	log := string(readBytes(t, a.snapshot().LogPath))
	if !strings.Contains(log, "Convertidos: 202;") {
		t.Fatal("el registro no contiene el resumen completo")
	}
}
