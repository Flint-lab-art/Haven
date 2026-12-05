package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type Store struct {
	DB *sql.DB
}

func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	databaseURL := url.URL{Scheme: "file", Path: path}
	query := databaseURL.Query()
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "journal_mode(WAL)")
	databaseURL.RawQuery = query.Encode()

	db, err := sql.Open("sqlite", databaseURL.String())
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect sqlite: %w", err)
	}
	store := &Store{DB: db}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS auth_state (id INTEGER PRIMARY KEY, totp_secret VARCHAR(128), enabled BOOLEAN NOT NULL DEFAULT 0, last_accepted_step INTEGER NOT NULL DEFAULT 0, pending_secret VARCHAR(128), failed_attempts INTEGER NOT NULL DEFAULT 0, locked_until INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS auth_sessions (id VARCHAR(36) PRIMARY KEY, token_hash VARCHAR(64) NOT NULL UNIQUE, expires_at INTEGER NOT NULL, created_at INTEGER NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS ix_auth_sessions_expires_at ON auth_sessions(expires_at)`,
		`CREATE TABLE IF NOT EXISTS monitored_services (id VARCHAR(36) PRIMARY KEY, name VARCHAR(120) NOT NULL UNIQUE, url VARCHAR(2048) NOT NULL, interval_seconds INTEGER NOT NULL DEFAULT 60, failure_threshold INTEGER NOT NULL DEFAULT 2, expected_status INTEGER NOT NULL DEFAULT 200, enabled BOOLEAN NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, container_name VARCHAR(128))`,
		`CREATE TABLE IF NOT EXISTS service_states (service_id VARCHAR(36) PRIMARY KEY REFERENCES monitored_services(id) ON DELETE CASCADE, status VARCHAR(16) NOT NULL DEFAULT 'unknown', last_checked_at INTEGER, last_success_at INTEGER, consecutive_failures INTEGER NOT NULL DEFAULT 0, last_http_status INTEGER, last_latency_ms INTEGER, error TEXT, container_status VARCHAR(32))`,
		`CREATE TABLE IF NOT EXISTS check_events (id VARCHAR(36) PRIMARY KEY, service_id VARCHAR(36) NOT NULL REFERENCES monitored_services(id) ON DELETE CASCADE, checked_at INTEGER NOT NULL, status VARCHAR(16) NOT NULL, http_status INTEGER, latency_ms INTEGER, error TEXT)`,
		`CREATE INDEX IF NOT EXISTS ix_check_events_checked_at ON check_events(checked_at)`,
		`CREATE INDEX IF NOT EXISTS ix_check_events_service_id ON check_events(service_id)`,
		`CREATE TABLE IF NOT EXISTS operation_audit (id VARCHAR(36) PRIMARY KEY, action VARCHAR(80) NOT NULL, target_id VARCHAR(36), outcome VARCHAR(24) NOT NULL, created_at INTEGER NOT NULL, details TEXT)`,
		`CREATE INDEX IF NOT EXISTS ix_operation_audit_created_at ON operation_audit(created_at)`,
		`CREATE TABLE IF NOT EXISTS notification_events (id VARCHAR(36) PRIMARY KEY, service_id VARCHAR(36) NOT NULL, status VARCHAR(16) NOT NULL, message TEXT NOT NULL, created_at INTEGER NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS ix_notification_events_service_id ON notification_events(service_id)`,
		`CREATE TABLE IF NOT EXISTS host_metric_samples (sampled_at INTEGER PRIMARY KEY, cpu_percent DOUBLE NOT NULL, memory_percent DOUBLE NOT NULL, disk_percent DOUBLE NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS backup_runs (id VARCHAR(36) PRIMARY KEY, service_id VARCHAR(32) NOT NULL, schedule_key VARCHAR(80) UNIQUE, trigger VARCHAR(16) NOT NULL, status VARCHAR(16) NOT NULL, archive_path TEXT, size_bytes INTEGER, started_at INTEGER NOT NULL, finished_at INTEGER, error TEXT, sha256 VARCHAR(64), cos_status VARCHAR(16), cos_error TEXT)`,
		`CREATE INDEX IF NOT EXISTS ix_backup_runs_started_at ON backup_runs(started_at)`,
	}
	for _, statement := range statements {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply sqlite schema: %w", err)
		}
	}
	columns, err := s.DB.QueryContext(ctx, `PRAGMA table_info(backup_runs)`)
	if err != nil {
		return fmt.Errorf("inspect backup schema: %w", err)
	}
	existing := map[string]bool{}
	for columns.Next() {
		var cid, notnull, primary int
		var name, dataType string
		var defaultValue any
		if err := columns.Scan(&cid, &name, &dataType, &notnull, &defaultValue, &primary); err != nil {
			columns.Close()
			return fmt.Errorf("read backup schema: %w", err)
		}
		existing[name] = true
	}
	if err := columns.Close(); err != nil {
		return fmt.Errorf("close backup schema query: %w", err)
	}
	for name, definition := range map[string]string{"sha256": "VARCHAR(64)", "cos_status": "VARCHAR(16)", "cos_error": "TEXT"} {
		if !existing[name] {
			if _, err := s.DB.ExecContext(ctx, `ALTER TABLE backup_runs ADD COLUMN `+name+` `+definition); err != nil {
				return fmt.Errorf("add backup column %s: %w", name, err)
			}
		}
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error {
	return s.DB.PingContext(ctx)
}
