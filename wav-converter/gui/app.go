package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type state struct {
	NativeFolderPicker bool     `json:"nativeFolderPicker"`
	Phase              string   `json:"phase"`
	Config             config   `json:"config"`
	Summary            summary  `json:"summary"`
	Issues             []issue  `json:"issues"`
	PlanID             string   `json:"planId"`
	Processed          int      `json:"processed"`
	Converted          int      `json:"converted"`
	Current            string   `json:"current"`
	LogPath            string   `json:"logPath"`
	Message            string   `json:"message"`
	CleanupID          string   `json:"cleanupId"`
	CleanupFiles       []string `json:"cleanupFiles"`
	CleanupWarnings    []issue  `json:"cleanupWarnings"`
	CleanupDeleted     int      `json:"cleanupDeleted"`
	CleanupFolders     int      `json:"cleanupFolders"`
}

type application struct {
	mu       sync.Mutex
	tools    tools
	state    state
	plan     *plan
	cancel   context.CancelFunc
	lastSeen time.Time
	workers  sync.WaitGroup
	closed   bool
	cleanup  []cleanupCandidate
	cache    *analysisCache
	failures map[string]conversionFailure
}

type conversionFailure struct {
	Job   job
	Info  os.FileInfo
	Issue issue
}

func newApplication(t tools) *application {
	return &application{
		tools:    t,
		state:    state{Phase: "idle", Config: config{Mode: "copy"}, NativeFolderPicker: nativeFolderPickerAvailable()},
		lastSeen: time.Now(),
	}
}

func (a *application) snapshot() state {
	a.mu.Lock()
	defer a.mu.Unlock()
	snapshot := a.state
	snapshot.Issues = append([]issue{}, snapshot.Issues...)
	snapshot.CleanupFiles = append([]string{}, snapshot.CleanupFiles...)
	snapshot.CleanupWarnings = append([]issue{}, snapshot.CleanupWarnings...)
	return snapshot
}

func (a *application) update(change func(*state)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	change(&a.state)
}

func active(phase string) bool {
	return phase == "analyzing" || phase == "converting" || phase == "checking" || phase == "cleaning"
}

func (a *application) startAnalysis(c config) error {
	return a.startAnalysisMode(c, false)
}

func (a *application) startRefresh(c config) error {
	return a.startAnalysisMode(c, true)
}

func (a *application) startAnalysisMode(c config, incremental bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return errors.New("la aplicacion se esta cerrando")
	}
	if active(a.state.Phase) {
		return errors.New("ya hay una operacion en curso")
	}
	c, err := normalizeConfig(c)
	if err != nil {
		return err
	}
	var previous *analysisCache
	if incremental {
		if a.cache == nil || !samePath(a.cache.Source, c.Source) {
			return errors.New("el origen ha cambiado; realiza un analisis completo")
		}
		previous = a.cache
	} else {
		a.cache = nil
		a.failures = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.plan = nil
	a.cleanup = nil
	old := a.state
	a.state = state{
		Phase: "analyzing", Config: c, Message: "Analizando WAV; no se modificara ningun archivo.",
		NativeFolderPicker: nativeFolderPickerAvailable(),
	}
	if incremental {
		a.state.Message = "Actualizando el analisis; no se modificara ningun archivo."
		a.state.LogPath = old.LogPath
		a.state.CleanupWarnings = old.CleanupWarnings
		a.state.CleanupDeleted = old.CleanupDeleted
		a.state.CleanupFolders = old.CleanupFolders
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		p, err := analyzeCached(ctx, c, a.tools, previous, func(path string, counts summary) {
			a.update(func(s *state) {
				s.Current = path
				s.Summary = counts
			})
		})
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cancel = nil
		a.state.Current = ""
		if p != nil {
			a.state.Summary = p.Summary
			a.state.Issues = p.Issues
		}
		if err != nil {
			a.state.Phase = "error"
			a.state.Message = err.Error()
			if errors.Is(err, context.Canceled) {
				a.state.Phase = "canceled"
				a.state.Message = "Analisis cancelado. No se han modificado los WAV."
			}
			return
		}
		if incremental {
			a.applyFailures(p)
			a.state.Summary = p.Summary
			a.state.Issues = p.Issues
		}
		a.cache = p.Cache
		a.plan = p
		a.state.PlanID = randomID()
		a.state.Phase = "ready"
		a.state.Message = "Analisis terminado. Revisa las cifras antes de confirmar."
	}()
	return nil
}

func (a *application) applyFailures(p *plan) {
	jobs := p.Jobs[:0]
	for _, j := range p.Jobs {
		failure, ok := a.failures[j.Source]
		current, present := p.Cache.Sources[j.Source]
		if ok && present && samePath(j.Target, failure.Job.Target) && sameFileSnapshot(failure.Info, current.Info) {
			p.Summary.Convertible--
			p.Summary.Errors++
			p.Issues = append(p.Issues, failure.Issue)
			continue
		}
		jobs = append(jobs, j)
	}
	p.Jobs = jobs
}

func (a *application) startConversion(id string) error {
	return a.startConversionWithWorkers(id, 1)
}

func (a *application) startConversionWithWorkers(id string, workers int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return errors.New("la aplicacion se esta cerrando")
	}
	if workers != 1 && workers != 2 {
		return errors.New("elige una o dos conversiones simultaneas")
	}
	if a.state.Phase != "ready" || a.plan == nil || id == "" || id != a.state.PlanID {
		return errors.New("el analisis no esta disponible; vuelve a analizar")
	}
	if len(a.plan.Jobs) == 0 {
		return errors.New("no hay archivos pendientes de conversion")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	p := a.plan
	a.cleanup = nil
	a.state.CleanupID = ""
	a.state.CleanupFiles = nil
	a.state.CleanupWarnings = nil
	a.state.Phase = "converting"
	a.state.PlanID = ""
	a.state.Processed = 0
	a.state.Converted = 0
	a.state.Message = "Convirtiendo. No desconectes el disco."
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		err := a.convertPlanWithWorkers(ctx, p, workers, a.tools.convert)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cancel = nil
		a.plan = nil
		a.state.Current = ""
		switch {
		case errors.Is(err, errTemporaryCleanup):
			a.state.Phase = "error"
			a.state.Message = err.Error()
		case errors.Is(err, context.Canceled):
			a.state.Phase = "canceled"
			a.state.Message = "Conversion cancelada. Se conservan las conversiones ya terminadas."
		case err != nil:
			a.state.Phase = "error"
			a.state.Message = err.Error()
		case a.state.Summary.Errors > 0:
			a.state.Phase = "done"
			a.state.Message = "Terminado con errores. Revisa la lista y el registro."
		default:
			a.state.Phase = "done"
			a.state.Message = "Terminado sin errores."
		}
	}()
	return nil
}

func (a *application) startCleanupCheck() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || active(a.state.Phase) || a.state.Phase == "cleaned" || len(a.state.Issues) == 0 || a.state.Config.Source == "" {
		return errors.New("no hay errores disponibles para revisar")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.cleanup = nil
	previousPhase := a.state.Phase
	previousMessage := a.state.Message
	root := a.state.Config.Source
	issues := append([]issue{}, a.state.Issues...)
	a.state.Phase = "checking"
	a.state.Message = "Verificando archivos con errores. No se eliminara nada sin confirmacion."
	a.state.CleanupID = ""
	a.state.CleanupFiles = nil
	a.state.CleanupWarnings = nil
	a.state.CleanupDeleted = 0
	a.state.CleanupFolders = 0
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		candidates, warnings, err := prepareCleanup(ctx, root, issues, a.tools, func(path string) {
			a.update(func(s *state) { s.Current = path })
		})
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cancel = nil
		a.state.Current = ""
		a.state.Phase = previousPhase
		a.state.Message = previousMessage
		if err != nil {
			a.state.Message = "Revision cancelada; no se ha eliminado ningun archivo."
			return
		}
		a.cleanup = candidates
		a.state.CleanupWarnings = warnings
		for _, candidate := range candidates {
			a.state.CleanupFiles = append(a.state.CleanupFiles, candidate.Path)
		}
		a.state.CleanupID = randomID()
		a.state.Message = "Revision terminada. Comprueba los archivos y avisos antes de decidir."
	}()
	return nil
}

func (a *application) startCleanup(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || active(a.state.Phase) || id == "" || id != a.state.CleanupID || len(a.cleanup) == 0 {
		return errors.New("la revision de archivos ya no es valida; vuelve a revisarlos")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	root := a.state.Config.Source
	c := a.state.Config
	cache := a.cache
	candidates := a.cleanup
	a.cleanup = nil
	a.plan = nil
	a.state.PlanID = ""
	a.state.CleanupID = ""
	a.state.Phase = "cleaning"
	a.state.Message = "Eliminando archivos confirmados. No desconectes el disco."
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		err := a.removeCandidates(ctx, root, candidates)
		var p *plan
		if err == nil && cache != nil {
			a.update(func(s *state) {
				s.Phase = "analyzing"
				s.Message = "Actualizando el analisis despues de la eliminacion."
				s.Summary = summary{}
			})
			p, err = analyzeCached(ctx, c, a.tools, cache, func(path string, counts summary) {
				a.update(func(s *state) { s.Current = path; s.Summary = counts })
			})
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cancel = nil
		a.state.Current = ""
		a.state.CleanupFiles = nil
		switch {
		case errors.Is(err, context.Canceled):
			a.state.Phase = "canceled"
			a.state.Message = "Eliminacion cancelada; los archivos ya eliminados no se recuperan. Vuelve a analizar."
		case err != nil:
			a.state.Phase = "error"
			a.state.Message = err.Error()
		default:
			if p == nil {
				a.state.Phase = "cleaned"
				a.state.Message = "Eliminacion terminada. Vuelve a analizar antes de convertir."
				break
			}
			a.applyFailures(p)
			a.cache = p.Cache
			a.plan = p
			a.state.Summary = p.Summary
			a.state.Issues = p.Issues
			a.state.PlanID = randomID()
			a.state.Phase = "ready"
			a.state.Message = fmt.Sprintf("Eliminados: %d archivos y %d carpetas vacias. Analisis actualizado.",
				a.state.CleanupDeleted, a.state.CleanupFolders)
		}
	}()
	return nil
}

func (a *application) convertPlan(ctx context.Context, p *plan) (result error) {
	return a.convertPlanWithWorkers(ctx, p, 1, a.tools.convert)
}

type conversionEvent struct {
	job     job
	started bool
	err     error
	done    chan struct{}
}

func (a *application) convertPlanWithWorkers(ctx context.Context, p *plan, workers int, convert func(context.Context, job, bool) error) (result error) {
	if workers != 1 && workers != 2 {
		return errors.New("elige una o dos conversiones simultaneas")
	}
	directory := p.Config.Source
	if p.Config.Mode == "copy" {
		directory = p.Config.Destination
	}
	if err := os.MkdirAll(directory, 0755); err != nil {
		return fmt.Errorf("no se pudo crear la carpeta de registro: %w", err)
	}
	file, err := os.CreateTemp(directory, "wav-converter-"+time.Now().Format("20060102-150405")+"-*.log")
	if err != nil {
		return fmt.Errorf("no se pudo crear el registro: %w", err)
	}
	defer func() {
		result = errors.Join(result, file.Close())
	}()
	a.update(func(s *state) { s.LogPath = file.Name() })
	write := func(message string) error {
		if err := logLine(file, message); err != nil {
			return fmt.Errorf("no se pudo escribir el registro: %w", err)
		}
		return nil
	}
	if err := write(fmt.Sprintf("Inicio. Modo=%s Origen=[%s] Destino=[%s] Conversiones simultaneas=%d",
		p.Config.Mode, p.Config.Source, p.Config.Destination, workers)); err != nil {
		return err
	}
	for _, issue := range p.Issues {
		if err := write(fmt.Sprintf("ERROR de analisis [%s]: %s", issue.Path, issue.Message)); err != nil {
			return err
		}
	}
	workCtx, stop := context.WithCancel(ctx)
	defer stop()
	work := make(chan job)
	events := make(chan conversionEvent, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				if workCtx.Err() != nil {
					return
				}
				events <- conversionEvent{job: j, started: true}
				err := convert(workCtx, j, p.Config.Mode == "overwrite")
				if errors.Is(err, errTemporaryCleanup) {
					stop()
				}
				done := make(chan struct{})
				events <- conversionEvent{job: j, err: err, done: done}
				<-done
			}
		}()
	}
	producerDone := make(chan struct{})
	go func() {
		defer close(producerDone)
		defer close(work)
		for _, j := range p.Jobs {
			select {
			case <-workCtx.Done():
				return
			case work <- j:
			}
		}
	}()
	go func() {
		wg.Wait()
		<-producerDone
		close(events)
	}()
	inProgress := make(map[string]bool)
	var fatal error
	for event := range events {
		j, err := event.job, event.err
		if event.started {
			inProgress[j.Source] = true
		} else {
			delete(inProgress, j.Source)
		}
		var current []string
		for path := range inProgress {
			current = append(current, path)
		}
		sort.Strings(current)
		a.update(func(s *state) { s.Current = strings.Join(current, " | ") })
		if event.started {
			continue
		}
		if errors.Is(err, context.Canceled) && workCtx.Err() != nil && !errors.Is(err, errTemporaryCleanup) {
			close(event.done)
			continue
		}
		message := fmt.Sprintf("OK [%s] -> [%s]", j.Source, j.Target)
		if err != nil {
			message = fmt.Sprintf("ERROR [%s]: %s", j.Source, err)
		}
		if fatal == nil {
			if logErr := write(message); logErr != nil {
				fatal = logErr
				stop()
			}
		}
		a.mu.Lock()
		a.state.Processed++
		if err != nil {
			a.state.Summary.Errors++
			failure := issue{Path: j.Source, Message: err.Error()}
			a.state.Issues = append(a.state.Issues, failure)
			if p.Cache != nil {
				if source, ok := p.Cache.Sources[j.Source]; ok {
					if a.failures == nil {
						a.failures = make(map[string]conversionFailure)
					}
					a.failures[j.Source] = conversionFailure{Job: j, Info: source.Info, Issue: failure}
				}
			}
		} else {
			a.state.Converted++
		}
		a.mu.Unlock()
		if errors.Is(err, errTemporaryCleanup) {
			fatal = errors.Join(fatal, err)
		}
		close(event.done)
	}
	if fatal != nil {
		return fatal
	}
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), write("CANCELADO por el usuario."))
	}
	snapshot := a.snapshot()
	return write(fmt.Sprintf("Convertidos: %d; compatibles: %d; ya convertidos: %d; errores: %d",
		snapshot.Converted, snapshot.Summary.Compatible, snapshot.Summary.Existing, snapshot.Summary.Errors))
}

func (a *application) cancelOperation() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

func (a *application) close() {
	a.mu.Lock()
	a.closed = true
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	a.workers.Wait()
}

type folder struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	FileSystem string `json:"fileSystem,omitempty"`
}

type folderListing struct {
	Path      string   `json:"path"`
	Parent    string   `json:"parent"`
	Folders   []folder `json:"folders"`
	Shortcuts []folder `json:"shortcuts"`
	Warnings  []string `json:"warnings"`
}

func listFolders(path string) (folderListing, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return folderListing{}, err
	}
	if strings.TrimSpace(path) == "" {
		path = home
	}
	path, err = directoryPath(path)
	if err != nil {
		return folderListing{}, err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return folderListing{}, err
	}
	mounts, warnings := mountedFolders()
	result := folderListing{
		Path: path, Parent: filepath.Dir(path), Folders: []folder{},
		Shortcuts: append([]folder{{Name: "Carpeta personal", Path: home}}, mounts...),
		Warnings:  warnings,
	}
	for _, entry := range entries {
		if entry.IsDir() {
			result.Folders = append(result.Folders, folder{Name: entry.Name(), Path: filepath.Join(path, entry.Name())})
		}
	}
	return result, nil
}
