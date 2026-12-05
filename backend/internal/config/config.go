package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Name                 string
	Environment          string
	BindHost             string
	BindPort             string
	DBPath               string
	Timezone             string
	AuthInitToken        string
	TOTPEncryptionKey    string
	CookieSecure         bool
	AllowPrivateTargets  bool
	BarkURL              string
	BarkKey              string
	BarkIconURL          string
	SessionTTLHours      int
	HostMetricsRetention int
	BackupTimezone       string
}

func Load() Config {
	dotEnvDir := "."
	if err := loadDotEnv(".env"); err != nil {
		if err := loadDotEnv("../.env"); err == nil {
			dotEnvDir = ".."
		}
	}
	cfg := Config{
		Name:                 value("HAVEN_APP_NAME", "Haven"),
		Environment:          value("HAVEN_ENVIRONMENT", "production"),
		BindHost:             value("HAVEN_BIND_HOST", "127.0.0.1"),
		BindPort:             value("HAVEN_BIND_PORT", "8000"),
		DBPath:               value("HAVEN_DB_PATH", "data/haven.db"),
		Timezone:             value("HAVEN_TIMEZONE", "UTC"),
		AuthInitToken:        os.Getenv("HAVEN_AUTH_INIT_TOKEN"),
		TOTPEncryptionKey:    os.Getenv("HAVEN_TOTP_ENCRYPTION_KEY"),
		CookieSecure:         boolean("HAVEN_COOKIE_SECURE", true),
		AllowPrivateTargets:  boolean("HAVEN_ALLOW_PRIVATE_TARGETS", false),
		BarkURL:              os.Getenv("HAVEN_BARK_URL"),
		BarkKey:              os.Getenv("HAVEN_BARK_KEY"),
		BarkIconURL:          strings.TrimRight(os.Getenv("HAVEN_BARK_ICON_URL"), "/"),
		SessionTTLHours:      integer("HAVEN_SESSION_TTL_HOURS", 24),
		HostMetricsRetention: integer("HAVEN_HOST_METRICS_RETENTION_DAYS", 30),
		BackupTimezone:       value("HAVEN_BACKUP_TIMEZONE", "Asia/Shanghai"),
	}
	if !filepath.IsAbs(cfg.DBPath) {
		cfg.DBPath = filepath.Join(dotEnvDir, cfg.DBPath)
	}
	return cfg
}

func loadDotEnv(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		os.Setenv(key, strings.Trim(strings.TrimSpace(raw), "\"'"))
	}
	return scanner.Err()
}

func value(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func boolean(key string, fallback bool) bool {
	value := strings.ToLower(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value == "1" || value == "true" || value == "yes" || value == "on"
}

func integer(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	var parsed int
	if _, err := fmt.Sscan(value, &parsed); err != nil {
		return fallback
	}
	return parsed
}

func DatabasePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return absolute
}
