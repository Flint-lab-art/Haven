package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

	for _, path := range []string{"/host", "/services", "/services/sample-id"} {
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
