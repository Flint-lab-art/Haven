package app

import (
	"context"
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
