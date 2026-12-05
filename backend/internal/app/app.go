package app

import (
	"context"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Flint-lab-art/Haven/backend/internal/config"
	"github.com/Flint-lab-art/Haven/backend/internal/host"
	"github.com/Flint-lab-art/Haven/backend/internal/store"
	"github.com/Flint-lab-art/Haven/backend/internal/web"
)

type App struct {
	config       config.Config
	store        *store.Store
	started      time.Time
	sampler      host.Sampler
	mu           sync.Mutex
	backupMu     sync.Mutex
	metrics      host.Metrics
	backupClock  func() time.Time
	backupRunner func(context.Context, string, string) (string, error)
}

func New(cfg config.Config, database *store.Store) *App {
	return &App{config: cfg, store: database, started: time.Now()}
}

func (a *App) Start(ctx context.Context) {
	a.sampleHost(ctx)
	go a.runScheduler(ctx)
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", a.health)
	mux.HandleFunc("GET /api/v1/auth/setup", a.authSetup)
	mux.HandleFunc("POST /api/v1/auth/enrollment", a.authEnrollment)
	mux.HandleFunc("POST /api/v1/auth/setup", a.authConfigure)
	mux.HandleFunc("POST /api/v1/auth/login", a.authLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", a.authLogout)
	mux.HandleFunc("GET /api/v1/status", a.requireSession(a.status))
	mux.HandleFunc("GET /api/v1/services/{id}", a.requireSession(a.serviceDetail))
	mux.HandleFunc("GET /api/v1/services/{id}/history", a.requireSession(a.serviceHistory))
	mux.HandleFunc("GET /api/v1/host", a.requireSession(a.hostMetrics))
	mux.HandleFunc("GET /api/v1/host/history", a.requireSession(a.hostHistory))
	mux.HandleFunc("GET /api/v1/services", a.requireSession(a.listServices))
	mux.HandleFunc("POST /api/v1/notifications/test", a.requireSession(a.testNotification))
	mux.HandleFunc("GET /api/v1/backups", a.requireSession(a.backupDashboard))
	mux.HandleFunc("GET /api/v1/backups/runs/{id}/download", a.requireSession(a.downloadBackup))
	mux.HandleFunc("GET /api/v1/backups/{service}", a.requireSession(a.backupServiceDetail))
	mux.HandleFunc("POST /api/v1/backups/{service}/run", a.requireSession(a.runBackupNow))
	mux.HandleFunc("POST /api/v1/services", a.requireSession(a.createService))
	mux.HandleFunc("PUT /api/v1/services/{id}", a.requireSession(a.updateService))
	mux.HandleFunc("DELETE /api/v1/services/{id}", a.requireSession(a.deleteService))
	mux.HandleFunc("POST /api/v1/services/{id}/check", a.requireSession(a.checkNow))

	dist, err := fs.Sub(web.Files, "dist")
	if err != nil {
		log.Printf("frontend assets unavailable: %v", err)
	} else {
		mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(mustSub(dist, "assets")))))
		mux.Handle("GET /haven-icon.png", http.FileServer(http.FS(dist)))
		mux.Handle("GET /haven-icon.jpg", http.FileServer(http.FS(dist)))
		mux.Handle("GET /haven-icon.jpeg", http.FileServer(http.FS(dist)))
		mux.Handle("GET /favicon-png.png", http.FileServer(http.FS(dist)))
		mux.Handle("GET /gongan.png", http.FileServer(http.FS(dist)))
		mux.Handle("GET /favicon.svg", http.StripPrefix("/", http.FileServer(http.FS(dist))))
		mux.HandleFunc("GET /{$}", a.index)
		mux.HandleFunc("GET /{path...}", a.spaFallback)
	}
	return mux
}

var Version = "dev"

func mustSub(root fs.FS, path string) fs.FS {
	assets, err := fs.Sub(root, path)
	if err != nil {
		return emptyFS{}
	}
	return assets
}

type emptyFS struct{}

func (emptyFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

func (a *App) index(w http.ResponseWriter, r *http.Request) {
	a.serveIndex(w)
}

func (a *App) serveIndex(w http.ResponseWriter) {
	data, err := web.Files.ReadFile("dist/index.html")
	if err != nil {
		http.Error(w, "frontend bundle is missing; rebuild the Haven binary", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (a *App) spaFallback(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	a.serveIndex(w)
}

func (a *App) health(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	status := http.StatusOK
	state := "ok"
	detail := any(nil)
	if err := a.store.Ping(r.Context()); err != nil {
		status = http.StatusServiceUnavailable
		state = "error"
		detail = "database check failed"
	}
	writeJSON(w, status, map[string]any{
		"status": state, "service": a.config.Name, "version": Version, "environment": a.config.Environment,
		"uptime_seconds": time.Since(a.started).Seconds(), "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
		"checks": map[string]any{"database": map[string]any{"status": state, "latency_ms": float64(time.Since(started).Microseconds()) / 1000, "detail": detail}},
	})
}

func (a *App) runScheduler(ctx context.Context) {
	checks := time.NewTicker(15 * time.Second)
	metrics := time.NewTicker(60 * time.Second)
	backups := time.NewTicker(30 * time.Second)
	defer checks.Stop()
	defer metrics.Stop()
	defer backups.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-checks.C:
			if err := a.checkDueServices(ctx); err != nil {
				log.Printf("scheduled service checks: %v", err)
			}
		case <-metrics.C:
			a.sampleHost(ctx)
		case <-backups.C:
			if err := a.runDueBackups(ctx); err != nil {
				log.Printf("scheduled backups: %v", err)
			}
		}
	}
}

func (a *App) sampleHost(ctx context.Context) {
	a.mu.Lock()
	metrics, err := a.sampler.Read()
	if err == nil {
		a.metrics = metrics
	}
	a.mu.Unlock()
	if err != nil {
		log.Printf("read host metrics: %v", err)
		return
	}
	_, err = a.store.DB.ExecContext(ctx, `INSERT INTO host_metric_samples(sampled_at,cpu_percent,memory_percent,disk_percent) VALUES(?,?,?,?) ON CONFLICT(sampled_at) DO UPDATE SET cpu_percent=excluded.cpu_percent,memory_percent=excluded.memory_percent,disk_percent=excluded.disk_percent`, metrics.SampledAt, metrics.CPUPercent, metrics.Memory.Percent, metrics.DiskRoot.Percent)
	if err != nil {
		log.Printf("persist host metrics: %v", err)
		return
	}
	cutoff := time.Now().Unix() - int64(a.config.HostMetricsRetention*24*60*60)
	if _, err := a.store.DB.ExecContext(ctx, `DELETE FROM host_metric_samples WHERE sampled_at < ?`, cutoff); err != nil {
		log.Printf("prune host metrics: %v", err)
	}
}
