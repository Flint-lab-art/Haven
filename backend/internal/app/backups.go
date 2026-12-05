package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	backupHelperPath    = "/usr/local/libexec/haven-backup"
	backupRootPath      = "/var/backups/haven"
	backupRecipientPath = "/etc/haven/backup-recipient"
)

type backupTarget struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Frequency   string `json:"frequency"`
	LastStatus  string `json:"last_status"`
	LastAt      *int64 `json:"last_at"`
	LastSize    *int64 `json:"last_size_bytes"`
	LastArchive string `json:"last_archive"`
}

type backupRun struct {
	ID         string `json:"id"`
	ServiceID  string `json:"service_id"`
	Trigger    string `json:"trigger"`
	Status     string `json:"status"`
	Archive    string `json:"archive,omitempty"`
	SizeBytes  *int64 `json:"size_bytes"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt *int64 `json:"finished_at"`
	Error      string `json:"error,omitempty"`
}

var backupTargets = []backupTarget{
	{ID: "vaultwarden", Name: "Vaultwarden", Frequency: "每天 03:30"},
	{ID: "siyuan", Name: "思源笔记", Frequency: "每天 03:30"},
	{ID: "beecount", Name: "Beecount", Frequency: "每天 03:30"},
	{ID: "bark", Name: "Bark", Frequency: "每季度 1 日 03:30"},
}

func (a *App) backupDashboard(w http.ResponseWriter, r *http.Request) {
	keyOutput, keyErr := os.ReadFile(backupRecipientPath)
	recipient := strings.TrimSpace(string(keyOutput))
	rows, err := a.store.DB.QueryContext(r.Context(), `SELECT id,service_id,trigger,status,archive_path,size_bytes,started_at,finished_at,error FROM backup_runs ORDER BY started_at DESC LIMIT 30`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read backup history")
		return
	}
	defer rows.Close()
	runs := make([]backupRun, 0)
	for rows.Next() {
		var run backupRun
		var archive, detail sql.NullString
		var size, finished sql.NullInt64
		if err := rows.Scan(&run.ID, &run.ServiceID, &run.Trigger, &run.Status, &archive, &size, &run.StartedAt, &finished, &detail); err != nil {
			writeError(w, http.StatusInternalServerError, "could not decode backup history")
			return
		}
		run.Archive, run.SizeBytes, run.FinishedAt = archive.String, nullableInt64(size), nullableInt64(finished)
		run.Error = detail.String
		if archive.Valid {
			run.Archive = filepath.Base(archive.String)
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read backup history")
		return
	}
	if err := rows.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not close backup history query")
		return
	}
	targets := append([]backupTarget(nil), backupTargets...)
	for i := range targets {
		var status, archive sql.NullString
		var at, size sql.NullInt64
		if err := a.store.DB.QueryRowContext(r.Context(), `SELECT status,started_at,archive_path,size_bytes FROM backup_runs WHERE service_id=? ORDER BY started_at DESC LIMIT 1`, targets[i].ID).Scan(&status, &at, &archive, &size); err == nil {
			targets[i].LastStatus, targets[i].LastAt, targets[i].LastSize = status.String, nullableInt64(at), nullableInt64(size)
			targets[i].LastArchive = filepath.Base(archive.String)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"recipient": recipient, "recipient_configured": keyErr == nil && strings.HasPrefix(recipient, "age1") && len(recipient) >= 20, "backup_root": backupRootPath, "targets": targets, "runs": runs})
}

func (a *App) runBackupNow(w http.ResponseWriter, r *http.Request) {
	serviceID := r.PathValue("service")
	if !isBackupTarget(serviceID) {
		writeError(w, http.StatusNotFound, "backup target not found")
		return
	}
	run, err := a.executeBackup(r.Context(), serviceID, "manual", "")
	if err != nil {
		a.audit(r, "backup.run", serviceID, "failed", err.Error())
		writeJSON(w, http.StatusBadGateway, map[string]any{"detail": err.Error(), "run": run})
		return
	}
	a.audit(r, "backup.run", serviceID, "succeeded", run.Archive)
	writeJSON(w, http.StatusOK, run)
}

func isBackupTarget(id string) bool {
	for _, target := range backupTargets {
		if target.ID == id {
			return true
		}
	}
	return false
}

func (a *App) executeBackup(ctx context.Context, serviceID, trigger, scheduleKey string) (backupRun, error) {
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	if !isBackupTarget(serviceID) {
		return backupRun{}, errors.New("backup target not allowed")
	}
	run := backupRun{ID: randomID(), ServiceID: serviceID, Trigger: trigger, Status: "running", StartedAt: nowEpoch()}
	if scheduleKey != "" {
		_, err := a.store.DB.ExecContext(ctx, `INSERT INTO backup_runs(id,service_id,schedule_key,trigger,status,started_at) VALUES(?,?,?,?,'running',?)`, run.ID, serviceID, scheduleKey, trigger, run.StartedAt)
		if err != nil {
			return run, err
		}
	} else if _, err := a.store.DB.ExecContext(ctx, `INSERT INTO backup_runs(id,service_id,trigger,status,started_at) VALUES(?,?,?,'running',?)`, run.ID, serviceID, trigger, run.StartedAt); err != nil {
		return run, err
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	command := exec.CommandContext(callCtx, "sudo", "-n", backupHelperPath, "run", serviceID, trigger)
	output, err := command.CombinedOutput()
	finished := nowEpoch()
	run.FinishedAt = &finished
	if err != nil {
		run.Status = "failed"
		run.Error = strings.TrimSpace(string(output))
		if run.Error == "" {
			run.Error = "备份辅助程序执行失败"
		}
		log.Printf("backup %s failed: %s", serviceID, run.Error)
		_, _ = a.store.DB.ExecContext(context.Background(), `UPDATE backup_runs SET status=?,finished_at=?,error=? WHERE id=?`, run.Status, finished, run.Error, run.ID)
		if a.config.BarkURL != "" && a.config.BarkKey != "" {
			go a.sendBark("备份失败", serviceID+": "+run.Error, "active")
		}
		return run, errors.New(run.Error)
	}
	run.Status = "succeeded"
	run.Archive = strings.TrimSpace(string(output))
	if run.Archive == "" || strings.Contains(run.Archive, "\n") || filepath.Base(run.Archive) != run.Archive {
		run.Status, run.Error = "failed", "备份辅助程序返回了无效归档名称"
		log.Printf("backup %s failed: %s", serviceID, run.Error)
		_, _ = a.store.DB.ExecContext(context.Background(), `UPDATE backup_runs SET status=?,finished_at=?,error=? WHERE id=?`, run.Status, finished, run.Error, run.ID)
		return run, errors.New(run.Error)
	}
	if info, statErr := filepath.Abs(filepath.Join(backupRootPath, run.Archive)); statErr == nil {
		if file, openErr := os.Stat(info); openErr == nil {
			size := file.Size()
			run.SizeBytes = &size
		}
	}
	_, _ = a.store.DB.ExecContext(context.Background(), `UPDATE backup_runs SET status=?,archive_path=?,size_bytes=?,finished_at=? WHERE id=?`, run.Status, filepath.Join(backupRootPath, run.Archive), run.SizeBytes, finished, run.ID)
	return run, nil
}

func (a *App) runDueBackups(ctx context.Context) error {
	location, err := time.LoadLocation(a.config.BackupTimezone)
	if err != nil {
		return fmt.Errorf("load backup timezone: %w", err)
	}
	now := time.Now().In(location)
	scheduleTime := time.Date(now.Year(), now.Month(), now.Day(), 3, 30, 0, 0, location)
	if now.Before(scheduleTime) {
		return nil
	}
	date := now.Format("2006-01-02")
	var scheduledErrors []error
	for _, serviceID := range []string{"vaultwarden", "siyuan", "beecount"} {
		key := "daily:" + serviceID + ":" + date
		if err := a.runScheduledBackup(ctx, serviceID, key); err != nil {
			scheduledErrors = append(scheduledErrors, fmt.Errorf("%s: %w", serviceID, err))
		}
	}
	if now.Day() == 1 && (now.Month() == time.January || now.Month() == time.April || now.Month() == time.July || now.Month() == time.October) {
		if err := a.runScheduledBackup(ctx, "bark", "quarterly:bark:"+now.Format("2006-01")); err != nil {
			scheduledErrors = append(scheduledErrors, fmt.Errorf("bark: %w", err))
		}
	}
	return errors.Join(scheduledErrors...)
}

func (a *App) runScheduledBackup(ctx context.Context, serviceID, scheduleKey string) error {
	var exists int
	err := a.store.DB.QueryRowContext(ctx, `SELECT 1 FROM backup_runs WHERE schedule_key=?`, scheduleKey).Scan(&exists)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	_, err = a.executeBackup(ctx, serviceID, "scheduled", scheduleKey)
	return err
}
