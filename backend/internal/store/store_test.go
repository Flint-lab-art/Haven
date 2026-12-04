package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenPreservesCompatibleSchema(t *testing.T) {
	database, err := Open(context.Background(), filepath.Join(t.TempDir(), "haven.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, table := range []string{"auth_state", "auth_sessions", "monitored_services", "service_states", "check_events", "operation_audit", "notification_events", "host_metric_samples"} {
		var name string
		if err := database.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Fatalf("missing table %s: %v", table, err)
		}
	}
}
