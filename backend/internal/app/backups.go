package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"mime"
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
	ID            string `json:"id"`
	Name          string `json:"name"`
	Frequency     string `json:"frequency"`
	LastStatus    string `json:"last_status"`
	LastAt        *int64 `json:"last_at"`
	LastSize      *int64 `json:"last_size_bytes"`
	LastArchive   string `json:"last_archive"`
	LastCOSStatus string `json:"last_cos_status"`
}

type backupRun struct {
	ID         string `json:"id"`
	ServiceID  string `json:"service_id"`
	Trigger    string `json:"trigger"`
	Status     string `json:"status"`
	Archive    string `json:"archive,omitempty"`
	SizeBytes  *int64 `json:"size_bytes"`
	SHA256     string `json:"sha256,omitempty"`
	COSStatus  string `json:"cos_status,omitempty"`
	COSError   string `json:"cos_error,omitempty"`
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
	rows, err := a.store.DB.QueryContext(r.Context(), `SELECT id,service_id,trigger,status,archive_path,size_bytes,started_at,finished_at,error,sha256,cos_status,cos_error FROM backup_runs ORDER BY started_at DESC LIMIT 30`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read backup history")
		return
	}
	defer rows.Close()
	runs := make([]backupRun, 0)
	for rows.Next() {
		var run backupRun
		var archive, detail, sha256, cosStatus, cosError sql.NullString
		var size, finished sql.NullInt64
		if err := rows.Scan(&run.ID, &run.ServiceID, &run.Trigger, &run.Status, &archive, &size, &run.StartedAt, &finished, &detail, &sha256, &cosStatus, &cosError); err != nil {
			writeError(w, http.StatusInternalServerError, "could not decode backup history")
			return
		}
		run.Archive, run.SizeBytes, run.FinishedAt = archive.String, nullableInt64(size), nullableInt64(finished)
		run.Error = detail.String
		run.SHA256, run.COSStatus, run.COSError = sha256.String, cosStatus.String, cosError.String
		if archive.Valid {
			run.Archive = archiveRelativePath(run.ServiceID, archive.String)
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
		var status, archive, cosStatus sql.NullString
		var at, size sql.NullInt64
		if err := a.store.DB.QueryRowContext(r.Context(), `SELECT status,started_at,archive_path,size_bytes,cos_status FROM backup_runs WHERE service_id=? ORDER BY started_at DESC LIMIT 1`, targets[i].ID).Scan(&status, &at, &archive, &size, &cosStatus); err == nil {
			targets[i].LastStatus, targets[i].LastAt, targets[i].LastSize = status.String, nullableInt64(at), nullableInt64(size)
			targets[i].LastArchive = archiveRelativePath(targets[i].ID, archive.String)
			targets[i].LastCOSStatus = cosStatus.String
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"recipient": recipient, "recipient_configured": keyErr == nil && strings.HasPrefix(recipient, "age1") && len(recipient) >= 20, "cos_enabled": strings.EqualFold(os.Getenv("HAVEN_COS_ENABLED"), "true"), "backup_root": backupRootPath, "targets": targets, "runs": runs})
}

func (a *App) backupServiceDetail(w http.ResponseWriter, r *http.Request) {
	serviceID := r.PathValue("service")
	if !isBackupTarget(serviceID) {
		writeError(w, http.StatusNotFound, "backup target not found")
		return
	}
	var recipient string
	keyOutput, keyErr := os.ReadFile(backupRecipientPath)
	recipient = strings.TrimSpace(string(keyOutput))
	rows, err := a.store.DB.QueryContext(r.Context(), `SELECT id,service_id,trigger,status,archive_path,size_bytes,started_at,finished_at,error,sha256,cos_status,cos_error FROM backup_runs WHERE service_id=? ORDER BY started_at DESC`, serviceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read backup history")
		return
	}
	defer rows.Close()
	runs := make([]backupRun, 0)
	for rows.Next() {
		var run backupRun
		var archive, detail, sha256, cosStatus, cosError sql.NullString
		var size, finished sql.NullInt64
		if err := rows.Scan(&run.ID, &run.ServiceID, &run.Trigger, &run.Status, &archive, &size, &run.StartedAt, &finished, &detail, &sha256, &cosStatus, &cosError); err != nil {
			writeError(w, http.StatusInternalServerError, "could not decode backup history")
			return
		}
		run.SizeBytes, run.FinishedAt, run.Error = nullableInt64(size), nullableInt64(finished), detail.String
		run.SHA256, run.COSStatus, run.COSError = sha256.String, cosStatus.String, cosError.String
		if archive.Valid {
			storedPath, ok := resolveStoredBackupPath(serviceID, archive.String)
			if !ok {
				continue
			}
			info, _ := os.Stat(storedPath)
			run.Archive = archiveRelativePath(serviceID, storedPath)
			size := info.Size()
			run.SizeBytes = &size
		}
		if run.Status == "succeeded" && !archive.Valid {
			continue
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read backup history")
		return
	}
	target := backupTarget{}
	for _, candidate := range backupTargets {
		if candidate.ID == serviceID {
			target = candidate
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"target":               target,
		"recipient_configured": keyErr == nil && strings.HasPrefix(recipient, "age1") && len(recipient) >= 20,
		"cos_enabled":          strings.EqualFold(os.Getenv("HAVEN_COS_ENABLED"), "true"),
		"backup_root":          backupRootPath,
		"runs":                 runs,
	})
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

func (a *App) downloadBackup(w http.ResponseWriter, r *http.Request) {
	var serviceID, archivePath, status string
	err := a.store.DB.QueryRowContext(r.Context(), `SELECT service_id,archive_path,status FROM backup_runs WHERE id=?`, r.PathValue("id")).Scan(&serviceID, &archivePath, &status)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "backup archive not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read backup record")
		return
	}
	if status != "succeeded" || !isBackupTarget(serviceID) {
		writeError(w, http.StatusNotFound, "backup archive not found")
		return
	}
	storedPath, ok := resolveStoredBackupPath(serviceID, archivePath)
	if !ok {
		writeError(w, http.StatusNotFound, "backup archive not found")
		return
	}
	file, err := os.Open(storedPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "backup archive is unavailable")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "backup archive is unavailable")
		return
	}
	filename := filepath.Base(archivePath)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	http.ServeContent(w, r, filename, info.ModTime(), file)
	a.audit(r, "backup.download", serviceID, "succeeded", filename)
}

func isStoredBackupPath(serviceID, archivePath string) bool {
	if !filepath.IsAbs(archivePath) || filepath.Clean(archivePath) != archivePath {
		return false
	}
	filename := filepath.Base(archivePath)
	if !validBackupArchivePath(serviceID, serviceID+"/"+filename) {
		return false
	}
	parent := filepath.Dir(archivePath)
	return parent == backupRootPath || parent == filepath.Join(backupRootPath, serviceID)
}

func resolveStoredBackupPath(serviceID, archivePath string) (string, bool) {
	if !isStoredBackupPath(serviceID, archivePath) {
		return "", false
	}
	candidates := []string{archivePath}
	if filepath.Dir(archivePath) == backupRootPath {
		candidates = append(candidates, filepath.Join(backupRootPath, serviceID, filepath.Base(archivePath)))
	}
	for _, candidate := range candidates {
		info, err := os.Lstat(candidate)
		if err == nil && info.Mode().IsRegular() {
			return candidate, true
		}
	}
	return "", false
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
	run := backupRun{ID: randomID(), ServiceID: serviceID, Trigger: trigger, Status: "running", StartedAt: a.backupNow().Unix()}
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
	var output string
	var err error
	if a.backupRunner != nil {
		output, err = a.backupRunner(callCtx, serviceID, trigger)
	} else {
		command := exec.CommandContext(callCtx, "sudo", "-n", backupHelperPath, "run", serviceID, trigger)
		var result []byte
		result, err = command.CombinedOutput()
		output = string(result)
	}
	finished := a.backupNow().Unix()
	run.FinishedAt = &finished
	if err != nil {
		run.Status = "failed"
		run.Error = strings.TrimSpace(output)
		if run.Error == "" {
			run.Error = "备份辅助程序执行失败"
		}
		log.Printf("backup %s failed: %s", serviceID, run.Error)
		_, _ = a.store.DB.ExecContext(context.Background(), `UPDATE backup_runs SET status=?,finished_at=?,error=?,cos_status=? WHERE id=?`, run.Status, finished, run.Error, "failed", run.ID)
		if a.config.BarkURL != "" && a.config.BarkKey != "" {
			go a.sendBark("备份失败", serviceID+": "+run.Error, "active")
		}
		return run, errors.New(run.Error)
	}
	run.Status = "succeeded"
	parts := strings.SplitN(strings.TrimSuffix(output, "\n"), "\t", 4)
	if len(parts) == 4 {
		run.Archive, run.SHA256, run.COSStatus, run.COSError = parts[0], parts[1], parts[2], parts[3]
	} else {
		run.Archive = strings.TrimSpace(output)
		run.COSStatus = "unknown"
	}
	if !validBackupArchivePath(serviceID, run.Archive) {
		run.Status, run.Error = "failed", "备份辅助程序返回了无效归档名称"
		log.Printf("backup %s failed: %s", serviceID, run.Error)
		_, _ = a.store.DB.ExecContext(context.Background(), `UPDATE backup_runs SET status=?,finished_at=?,error=? WHERE id=?`, run.Status, finished, run.Error, run.ID)
		return run, errors.New(run.Error)
	}
	if run.SHA256 != "" && (len(run.SHA256) != 64 || strings.Trim(run.SHA256, "0123456789abcdef") != "") {
		run.Status, run.Error = "failed", "helper returned an invalid SHA-256 checksum"
		_, _ = a.store.DB.ExecContext(context.Background(), `UPDATE backup_runs SET status=?,finished_at=?,error=?,cos_status=? WHERE id=?`, run.Status, finished, run.Error, "failed", run.ID)
		return run, errors.New(run.Error)
	}
	if run.COSStatus != "disabled" && run.COSStatus != "succeeded" && run.COSStatus != "failed" && run.COSStatus != "unknown" {
		run.COSStatus = "unknown"
	}
	archivePath := filepath.Join(backupRootPath, run.Archive)
	if file, openErr := os.Stat(archivePath); openErr == nil && file.Mode().IsRegular() {
		size := file.Size()
		run.SizeBytes = &size
	}
	_, _ = a.store.DB.ExecContext(context.Background(), `UPDATE backup_runs SET status=?,archive_path=?,size_bytes=?,finished_at=?,sha256=?,cos_status=?,cos_error=? WHERE id=?`, run.Status, archivePath, run.SizeBytes, finished, run.SHA256, run.COSStatus, run.COSError, run.ID)
	if run.COSStatus == "failed" && a.config.BarkURL != "" && a.config.BarkKey != "" {
		go a.sendBark("COS 异地备份失败", serviceID+": "+run.COSError, "active")
	}
	return run, nil
}

func validBackupArchivePath(serviceID, archive string) bool {
	if !isBackupTarget(serviceID) || strings.ContainsAny(archive, "\\\n\r") {
		return false
	}
	parts := strings.Split(archive, "/")
	return len(parts) == 2 && parts[0] == serviceID && parts[1] != "" && filepath.Base(parts[1]) == parts[1] && strings.HasPrefix(parts[1], "haven-") && strings.HasSuffix(parts[1], ".tar.gz.age")
}

func archiveRelativePath(serviceID, archivePath string) string {
	base := filepath.Base(archivePath)
	if filepath.Dir(archivePath) != filepath.Join(backupRootPath, serviceID) {
		return base
	}
	if !validBackupArchivePath(serviceID, serviceID+"/"+base) {
		return base
	}
	return serviceID + "/" + base
}

func (a *App) runDueBackups(ctx context.Context) error {
	location, err := time.LoadLocation(a.config.BackupTimezone)
	if err != nil {
		return fmt.Errorf("load backup timezone: %w", err)
	}
	now := a.backupNow().In(location)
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
	rows, err := a.store.DB.QueryContext(ctx, `SELECT status,started_at,finished_at FROM backup_runs WHERE schedule_key=? OR schedule_key LIKE ? ORDER BY started_at DESC`, scheduleKey, scheduleKey+":retry:%")
	if err != nil {
		return err
	}
	var latestStatus string
	var latestStarted int64
	var latestFinished sql.NullInt64
	for rows.Next() {
		var status string
		var started int64
		var finished sql.NullInt64
		if err := rows.Scan(&status, &started, &finished); err != nil {
			rows.Close()
			return err
		}
		if latestStatus == "" {
			latestStatus, latestStarted, latestFinished = status, started, finished
		}
		if status == "succeeded" {
			rows.Close()
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	now := a.backupNow().Unix()
	if latestStatus == "running" && now-latestStarted < int64(30*time.Minute/time.Second) || latestStatus == "failed" && latestFinished.Valid && now-latestFinished.Int64 < int64(15*time.Minute/time.Second) {
		return nil
	}
	attemptKey := scheduleKey
	if latestStatus != "" {
		attemptKey += ":retry:" + randomID()
	}
	_, err = a.executeBackup(ctx, serviceID, "scheduled", attemptKey)
	return err
}

func (a *App) backupNow() time.Time {
	if a.backupClock != nil {
		return a.backupClock()
	}
	return time.Now()
}
