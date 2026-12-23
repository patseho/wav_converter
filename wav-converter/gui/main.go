package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed ui.html
var page string

func startBrowserCommand(command *exec.Cmd, url string) error {
	if err := command.Start(); err != nil {
		return err
	}
	go func() {
		if err := command.Wait(); err != nil {
			showFatal("No se pudo abrir el navegador. Abre esta direccion manualmente:\n" + url + "\n\n" + err.Error())
		}
	}()
	return nil
}

func randomID() string {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(fmt.Sprintf("no se pudo generar el identificador de sesion: %v", err))
	}
	return hex.EncodeToString(value[:])
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		fmt.Fprintln(os.Stderr, "No se pudo responder a la interfaz:", err)
	}
}

func requestError(w http.ResponseWriter, err error) {
	respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

func decodeRequest(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("solicitud no valida: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("se esperaba un unico objeto JSON")
	}
	return nil
}

func apiHandler(a *application, token, host string, shutdown func()) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, a.snapshot())
	})
	mux.HandleFunc("GET /api/folders", func(w http.ResponseWriter, r *http.Request) {
		listing, err := listFolders(r.URL.Query().Get("path"))
		if err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusOK, listing)
	})
	mux.HandleFunc("GET /api/filesystem", func(w http.ResponseWriter, r *http.Request) {
		filesystem, err := filesystemForPath(r.URL.Query().Get("path"))
		if err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusOK, map[string]string{"fileSystem": filesystem})
	})
	mux.HandleFunc("POST /api/pick-folder", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Target      string `json:"target"`
			InitialPath string `json:"initialPath"`
		}
		if err := decodeRequest(w, r, &body); err != nil {
			requestError(w, err)
			return
		}
		if body.Target != "source" && body.Target != "destination" {
			requestError(w, errors.New("elige origen o destino"))
			return
		}
		if !nativeFolderPickerAvailable() {
			respond(w, http.StatusOK, map[string]any{"available": false, "selected": false})
			return
		}
		path, selected, err := pickFolder(r.Context(), body.Target, body.InitialPath)
		if err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusOK, map[string]any{"available": true, "path": path, "selected": selected})
	})
	mux.HandleFunc("POST /api/analyze", func(w http.ResponseWriter, r *http.Request) {
		var c config
		if err := decodeRequest(w, r, &c); err != nil {
			requestError(w, err)
			return
		}
		if err := a.startAnalysis(c); err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusAccepted, a.snapshot())
	})
	mux.HandleFunc("POST /api/refresh", func(w http.ResponseWriter, r *http.Request) {
		var c config
		if err := decodeRequest(w, r, &c); err != nil {
			requestError(w, err)
			return
		}
		if err := a.startRefresh(c); err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusAccepted, a.snapshot())
	})
	mux.HandleFunc("POST /api/convert", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			PlanID  string `json:"planId"`
			Confirm bool   `json:"confirm"`
			Workers *int   `json:"workers"`
		}
		if err := decodeRequest(w, r, &body); err != nil {
			requestError(w, err)
			return
		}
		if !body.Confirm {
			requestError(w, errors.New("es necesario confirmar la operacion"))
			return
		}
		workers := 1
		if body.Workers != nil {
			workers = *body.Workers
		}
		if err := a.startConversionWithWorkers(body.PlanID, workers); err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusAccepted, a.snapshot())
	})
	mux.HandleFunc("POST /api/cancel", func(w http.ResponseWriter, r *http.Request) {
		a.cancelOperation()
		respond(w, http.StatusAccepted, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/cleanup/check", func(w http.ResponseWriter, r *http.Request) {
		if err := a.startCleanupCheck(); err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusAccepted, a.snapshot())
	})
	mux.HandleFunc("POST /api/cleanup/delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			CleanupID string `json:"cleanupId"`
			Confirm   bool   `json:"confirm"`
		}
		if err := decodeRequest(w, r, &body); err != nil {
			requestError(w, err)
			return
		}
		if !body.Confirm {
			requestError(w, errors.New("es necesario confirmar la eliminacion"))
			return
		}
		if err := a.startCleanup(body.CleanupID); err != nil {
			requestError(w, err)
			return
		}
		respond(w, http.StatusAccepted, a.snapshot())
	})
	mux.HandleFunc("GET /api/log", func(w http.ResponseWriter, r *http.Request) {
		path := a.snapshot().LogPath
		if path == "" {
			requestError(w, errors.New("todavia no se ha creado un registro"))
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("POST /api/shutdown", func(w http.ResponseWriter, r *http.Request) {
		if active(a.snapshot().Phase) {
			requestError(w, errors.New("cancela o termina la operacion antes de cerrar"))
			return
		}
		respond(w, http.StatusOK, map[string]bool{"ok": true})
		go shutdown()
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; form-action 'none'")
		if r.Host != host {
			http.Error(w, "Host no permitido", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if _, err := io.WriteString(w, page); err != nil {
				fmt.Fprintln(os.Stderr, "No se pudo mostrar la interfaz:", err)
			}
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "Sesion no autorizada; abre la aplicacion desde su lanzador.", http.StatusUnauthorized)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+host {
			http.Error(w, "Origen no permitido", http.StatusForbidden)
			return
		}
		a.mu.Lock()
		a.lastSeen = time.Now()
		a.mu.Unlock()
		mux.ServeHTTP(w, r)
	})
}

func packageRoot() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	root := filepath.Dir(path)
	if runtime.GOOS == "darwin" && filepath.Base(root) == "MacOS" &&
		filepath.Base(filepath.Dir(root)) == "Contents" {
		root = filepath.Dir(filepath.Dir(filepath.Dir(root)))
	}
	return root, nil
}

func run() error {
	noBrowser := flag.Bool("no-browser", false, "mostrar la direccion local sin abrir el navegador")
	flag.Parse()
	root, err := packageRoot()
	if err != nil {
		return err
	}
	t, err := locateTools(root)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	err = runVersion(ctx, t)
	cancel()
	if err != nil {
		return fmt.Errorf("no se pudo ejecutar FFmpeg: %w", err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	a := newApplication(t)
	token := randomID()
	host := listener.Addr().String()
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	shutdown := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "No se pudo cerrar el servidor local:", err)
		}
	}
	server.Handler = apiHandler(a, token, host, shutdown)
	signalContext, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-signalContext.Done():
				a.cancelOperation()
				shutdown()
				return
			case <-ticker.C:
				a.mu.Lock()
				expired := time.Since(a.lastSeen) > 2*time.Minute && !active(a.state.Phase)
				a.mu.Unlock()
				if expired {
					shutdown()
					return
				}
			}
		}
	}()
	url := "http://" + host + "/#" + token
	fmt.Println("wav-converter:", url)
	if !*noBrowser {
		if err := openURL(url); err != nil {
			showFatal("No se pudo abrir el navegador. Abre esta direccion manualmente:\n" + url + "\n\n" + err.Error())
		}
	}
	err = server.Serve(listener)
	a.close()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func main() {
	if err := run(); err != nil {
		showFatal(err.Error())
		os.Exit(1)
	}
}
