package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Flint-lab-art/Haven/backend/internal/config"
	"github.com/Flint-lab-art/Haven/backend/internal/store"
)

func TestAPIAndEmbeddedFrontend(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	cfg := config.Config{Name: "Haven", Environment: "test", AllowPrivateTargets: true, SessionTTLHours: 24}
	a := New(cfg, database)
	server := httptest.NewServer(a.Handler())
	defer server.Close()

	response, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(page), "/assets/index-") {
		t.Fatalf("embedded frontend response status=%d", response.StatusCode)
	}

	response, err = http.Get(server.URL + "/favicon.svg")
	if err != nil {
		t.Fatal(err)
	}
	icon, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(string(icon), "<svg") {
		t.Fatalf("favicon response status=%d", response.StatusCode)
	}

	response, err = http.Get(server.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	var health struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(response.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || health.Version != Version {
		t.Fatalf("health version=%q status=%d", health.Version, response.StatusCode)
	}

	response, err = http.Get(server.URL + "/api/v1/auth/setup")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("setup endpoint status=%d", response.StatusCode)
	}

	response, err = http.Get(server.URL + "/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("protected endpoint status=%d, want 401", response.StatusCode)
	}

	for _, path := range []string{"/host", "/services", "/services/sample-id", "/backups", "/backups/bark"} {
		response, err = http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusOK || !strings.Contains(string(body), "<div id=\"app\"></div>") {
			t.Fatalf("route %s did not serve SPA entry: status=%d", path, response.StatusCode)
		}
	}

	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer probe.Close()
	_, err = database.DB.Exec(`INSERT INTO monitored_services(id,name,url,interval_seconds,failure_threshold,expected_status,enabled,created_at) VALUES('svc','local',?,30,1,204,1,1)`, probe.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.DB.Exec(`INSERT INTO service_states(service_id,status,consecutive_failures) VALUES('svc','unknown',0)`)
	if err != nil {
		t.Fatal(err)
	}
	service, err := a.getService(context.Background(), "svc")
	if err != nil {
		t.Fatal(err)
	}
	a.checkService(context.Background(), service)
	service, err = a.getService(context.Background(), "svc")
	if err != nil {
		t.Fatal(err)
	}
	if service.State.Status != "up" || service.State.HTTPStatus == nil || *service.State.HTTPStatus != http.StatusNoContent {
		t.Fatalf("unexpected check state: %+v", service.State)
	}
}

func TestSendBarkUsesPushJSONAPI(t *testing.T) {
	var received struct {
		DeviceKey string `json:"device_key"`
		Title     string `json:"title"`
		Body      string `json:"body"`
		Group     string `json:"group"`
		Level     string `json:"level"`
		Icon      string `json:"icon"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/push" {
			t.Errorf("unexpected Bark request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected Content-Type: %q", r.Header.Get("Content-Type"))
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode Bark request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer server.Close()

	a := &App{config: config.Config{BarkURL: server.URL, BarkKey: "device-secret", BarkIconURL: "https://haven.example.com/favicon.png"}}
	message, err := a.sendBarkRequest(context.Background(), "服务异常", "网站: endpoint request failed", "active")
	if err != nil || message != "success" {
		t.Fatalf("send bark result=%q error=%v", message, err)
	}
	if received.DeviceKey != "device-secret" || received.Title != "服务异常" || received.Body != "网站: endpoint request failed" || received.Group != "Haven" || received.Level != "active" || received.Icon != "https://haven.example.com/favicon.png" {
		t.Fatalf("unexpected Bark payload: %+v", received)
	}
}

func TestNotificationTestRequiresAuthentication(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	app := New(config.Config{}, database)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/test", nil)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401", response.Code)
	}
}

func TestBackupAPIRequiresAuthentication(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	app := New(config.Config{}, database)
	for _, endpoint := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/backups"},
		{http.MethodGet, "/api/v1/backups/bark"},
		{http.MethodGet, "/api/v1/backups/runs/run-id/download"},
		{http.MethodPost, "/api/v1/backups/vaultwarden/run"},
	} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(endpoint.method, endpoint.path, nil)
		app.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s status=%d, want 401", endpoint.method, endpoint.path, response.Code)
		}
	}
}

func TestStoredBackupPathAllowlist(t *testing.T) {
	valid := []string{
		"/var/backups/haven/bark/haven-bark-quarterly-20261205T023400Z.tar.gz.age",
		"/var/backups/haven/haven-bark-quarterly-20261205T023400Z.tar.gz.age",
	}
	for _, path := range valid {
		if !isStoredBackupPath("bark", path) {
			t.Errorf("expected stored backup path %q to be allowed", path)
		}
	}
	invalid := []string{
		"/var/backups/haven/other/haven-bark.tar.gz.age",
		"/var/backups/haven/bark/../haven-bark.tar.gz.age",
		"/etc/haven/haven-bark.tar.gz.age",
		"/var/backups/haven/bark/notes.txt",
	}
	for _, path := range invalid {
		if isStoredBackupPath("bark", path) {
			t.Errorf("unexpectedly allowed stored backup path %q", path)
		}
	}
}

func TestBackupTargetAllowlist(t *testing.T) {
	for _, target := range []string{"vaultwarden", "siyuan", "beecount", "bark"} {
		if !isBackupTarget(target) {
			t.Errorf("expected %q to be an allowed backup target", target)
		}
	}
	for _, target := range []string{"haven", "..", "../../etc", ""} {
		if isBackupTarget(target) {
			t.Errorf("unexpectedly allowed backup target %q", target)
		}
	}
}

func TestBackupArchivePathValidation(t *testing.T) {
	for _, archive := range []string{
		"bark/haven-bark-quarterly-20261205T023400Z.tar.gz.age",
		"siyuan/haven-siyuan-daily-20261205T023400Z.tar.gz.age",
	} {
		service := strings.SplitN(archive, "/", 2)[0]
		if !validBackupArchivePath(service, archive) {
			t.Errorf("expected safe archive path %q", archive)
		}
	}
	for _, archive := range []string{
		"/var/backups/haven/bark/haven-bark.tar.gz.age",
		"bark/../haven-bark.tar.gz.age",
		"siyuan/bark/haven-bark.tar.gz.age",
		"bark\\haven-bark.tar.gz.age",
		"bark/haven-bark.tar.gz.age\nextra",
	} {
		if validBackupArchivePath("bark", archive) {
			t.Errorf("unexpectedly accepted unsafe archive path %q", archive)
		}
	}
}

func TestBackupScheduleCatchesUpOnceAfterScheduledTime(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 5, 3, 29, 0, 0, location)
	var calls atomic.Int32
	app := New(config.Config{BackupTimezone: "Asia/Shanghai"}, database)
	app.backupClock = func() time.Time { return now }
	app.backupRunner = func(_ context.Context, serviceID, trigger string) (string, error) {
		if trigger != "scheduled" {
			t.Errorf("trigger=%q, want scheduled", trigger)
		}
		calls.Add(1)
		return serviceID + "/haven-" + serviceID + "-daily-20261205T000000Z.tar.gz.age", nil
	}

	if err := app.runDueBackups(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatalf("backup ran before scheduled time: calls=%d", calls.Load())
	}

	now = now.Add(2 * time.Minute)
	if err := app.runDueBackups(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("catch-up ran %d backups, want 3 daily targets", calls.Load())
	}
	if err := app.runDueBackups(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("successful schedule repeated: calls=%d", calls.Load())
	}
}

func TestQuarterlyScheduleIncludesBark(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, time.January, 1, 4, 0, 0, 0, location)
	var targets []string
	app := New(config.Config{BackupTimezone: "Asia/Shanghai"}, database)
	app.backupClock = func() time.Time { return now }
	app.backupRunner = func(_ context.Context, serviceID, _ string) (string, error) {
		targets = append(targets, serviceID)
		return serviceID + "/haven-" + serviceID + "-daily-20270101T000000Z.tar.gz.age", nil
	}
	if err := app.runDueBackups(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"vaultwarden", "siyuan", "beecount", "bark"}
	if strings.Join(targets, ",") != strings.Join(want, ",") {
		t.Fatalf("scheduled targets=%v, want %v", targets, want)
	}
}

func TestScheduledBackupRetriesAfterCooldown(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	now := time.Date(2026, time.December, 5, 4, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	app := New(config.Config{}, database)
	app.backupClock = func() time.Time { return now }
	app.backupRunner = func(_ context.Context, serviceID, _ string) (string, error) {
		if calls.Add(1) == 1 {
			return "", errors.New("simulated helper failure")
		}
		return serviceID + "/haven-" + serviceID + "-daily-20261205T040000Z.tar.gz.age", nil
	}

	key := "daily:vaultwarden:2026-12-05"
	if err := app.runScheduledBackup(context.Background(), "vaultwarden", key); err == nil {
		t.Fatal("first backup should fail")
	}
	if err := app.runScheduledBackup(context.Background(), "vaultwarden", key); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("retry was not rate limited: calls=%d", calls.Load())
	}

	now = now.Add(16 * time.Minute)
	if err := app.runScheduledBackup(context.Background(), "vaultwarden", key); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("backup was not retried after cooldown: calls=%d", calls.Load())
	}
	if err := app.runScheduledBackup(context.Background(), "vaultwarden", key); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("successful retry repeated: calls=%d", calls.Load())
	}
}

func TestBackupFailureSendsBarkAlert(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	alertReceived := make(chan struct{}, 1)
	bark := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode Bark payload: %v", err)
		}
		if payload["title"] != "备份失败" || !strings.Contains(payload["body"], "simulated helper failure") {
			t.Errorf("unexpected backup failure alert: %+v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
		alertReceived <- struct{}{}
	}))
	defer bark.Close()

	app := New(config.Config{BarkURL: bark.URL, BarkKey: "device-key"}, database)
	app.backupRunner = func(context.Context, string, string) (string, error) {
		return "simulated helper failure", errors.New("helper exited with failure")
	}
	if _, err := app.executeBackup(context.Background(), "bark", "manual", ""); err == nil {
		t.Fatal("backup should fail in the test")
	}
	select {
	case <-alertReceived:
	case <-time.After(2 * time.Second):
		t.Fatal("backup failure did not send a Bark alert")
	}
}

func TestBackupRunPersistsArchiveHashAndCOSStatus(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	app := New(config.Config{}, database)
	app.backupRunner = func(context.Context, string, string) (string, error) {
		return "vaultwarden/haven-vaultwarden-daily-20261205T123000Z.tar.gz.age\t0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\tsucceeded\t", nil
	}
	run, err := app.executeBackup(context.Background(), "vaultwarden", "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	wantHash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if run.SHA256 != wantHash || run.COSStatus != "succeeded" {
		t.Fatalf("parsed backup metadata = hash %q COS %q", run.SHA256, run.COSStatus)
	}
	var sha256, cosStatus string
	if err := database.DB.QueryRow(`SELECT sha256,cos_status FROM backup_runs WHERE id=?`, run.ID).Scan(&sha256, &cosStatus); err != nil {
		t.Fatal(err)
	}
	if sha256 != run.SHA256 || cosStatus != run.COSStatus {
		t.Fatalf("persisted backup metadata = hash %q COS %q", sha256, cosStatus)
	}
}

func TestStoreMigratesBackupVerificationColumns(t *testing.T) {
	database, err := store.Open(context.Background(), t.TempDir()+"/haven.db")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, column := range []string{"sha256", "cos_status", "cos_error"} {
		var count int
		if err := database.DB.QueryRow(`SELECT count(*) FROM pragma_table_info('backup_runs') WHERE name=?`, column).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Errorf("backup_runs column %q missing", column)
		}
	}
}
