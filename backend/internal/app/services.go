package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

type serviceInput struct {
	Name             string  `json:"name"`
	URL              string  `json:"url"`
	IntervalSeconds  int     `json:"interval_seconds"`
	FailureThreshold int     `json:"failure_threshold"`
	ExpectedStatus   int     `json:"expected_status"`
	ContainerName    *string `json:"container_name"`
	Enabled          *bool   `json:"enabled"`
}

type serviceState struct {
	Status              string  `json:"status"`
	ContainerStatus     *string `json:"container_status"`
	LastCheckedAt       *int64  `json:"last_checked_at"`
	LastSuccessAt       *int64  `json:"last_success_at"`
	ConsecutiveFailures int     `json:"consecutive_failures"`
	HTTPStatus          *int    `json:"http_status"`
	LatencyMS           *int64  `json:"latency_ms"`
	Error               *string `json:"error"`
}

type monitoredService struct {
	ID               string       `json:"id"`
	Name             string       `json:"name"`
	URL              string       `json:"url"`
	IntervalSeconds  int          `json:"interval_seconds"`
	FailureThreshold int          `json:"failure_threshold"`
	ExpectedStatus   int          `json:"expected_status"`
	ContainerName    *string      `json:"container_name"`
	Enabled          bool         `json:"enabled"`
	State            serviceState `json:"state"`
	rawURL           string
}

func (a *App) status(w http.ResponseWriter, r *http.Request) {
	services, err := a.queryServices(r.Context(), `ORDER BY s.name`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read service status")
		return
	}
	down := 0
	for _, service := range services {
		if service.State.Status == "down" {
			down++
		}
	}
	state := "ok"
	if down > 0 {
		state = "degraded"
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": state, "services_total": len(services), "services_down": down, "services": services})
}

func (a *App) listServices(w http.ResponseWriter, r *http.Request) {
	services, err := a.queryServices(r.Context(), `ORDER BY s.name`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list services")
		return
	}
	writeJSON(w, http.StatusOK, services)
}

func (a *App) serviceDetail(w http.ResponseWriter, r *http.Request) {
	service, err := a.getService(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "service not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read service")
		return
	}
	writeJSON(w, http.StatusOK, service)
}

func (a *App) serviceHistory(w http.ResponseWriter, r *http.Request) {
	hours := 24
	if raw := r.URL.Query().Get("hours"); raw != "" {
		if _, err := fmt.Sscan(raw, &hours); err != nil || hours < 1 || hours > 168 {
			writeError(w, http.StatusUnprocessableEntity, "hours must be between 1 and 168")
			return
		}
	}
	id := r.PathValue("id")
	if _, err := a.getService(r.Context(), id); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "service not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read service")
		return
	}
	rows, err := a.store.DB.QueryContext(r.Context(), `SELECT checked_at,status,http_status,latency_ms,error FROM check_events WHERE service_id=? AND checked_at>=? ORDER BY checked_at LIMIT 1000`, id, nowEpoch()-int64(hours*3600))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read service history")
		return
	}
	defer rows.Close()
	samples := make([]map[string]any, 0)
	for rows.Next() {
		var checked int64
		var state string
		var status, latency sql.NullInt64
		var detail sql.NullString
		if err := rows.Scan(&checked, &state, &status, &latency, &detail); err != nil {
			writeError(w, http.StatusInternalServerError, "could not decode service history")
			return
		}
		samples = append(samples, map[string]any{
			"checked_at": checked, "status": state,
			"http_status": nullableInt(status), "latency_ms": nullableInt(latency),
			"error": nullableString(detail),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"hours": hours, "samples": samples})
}

func nullableInt(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

func (a *App) testNotification(w http.ResponseWriter, r *http.Request) {
	message, err := a.sendBarkRequest(r.Context(), "Haven 测试通知", "这是一条 Haven Bark 测试消息。", "active")
	if err != nil {
		a.audit(r, "notification.test", "bark", "failed", err.Error())
		status := http.StatusBadGateway
		if err.Error() == "Bark is not configured" {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, err.Error())
		return
	}
	a.audit(r, "notification.test", "bark", "succeeded", "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent", "message": message})
}

func (a *App) queryServices(ctx context.Context, order string, args ...any) ([]monitoredService, error) {
	rows, err := a.store.DB.QueryContext(ctx, `SELECT s.id,s.name,s.url,s.interval_seconds,s.failure_threshold,s.expected_status,s.container_name,s.enabled,st.status,st.container_status,st.last_checked_at,st.last_success_at,st.consecutive_failures,st.last_http_status,st.last_latency_ms,st.error FROM monitored_services s LEFT JOIN service_states st ON st.service_id=s.id `+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	services := make([]monitoredService, 0)
	for rows.Next() {
		var service monitoredService
		var rawURL string
		var nullableStatus, containerStatus, lastError sql.NullString
		var lastChecked, lastSuccess, latency sql.NullInt64
		var httpStatus sql.NullInt64
		var enabled int
		var failures int
		if err := rows.Scan(&service.ID, &service.Name, &rawURL, &service.IntervalSeconds, &service.FailureThreshold, &service.ExpectedStatus, &service.ContainerName, &enabled, &nullableStatus, &containerStatus, &lastChecked, &lastSuccess, &failures, &httpStatus, &latency, &lastError); err != nil {
			return nil, err
		}
		service.rawURL = rawURL
		service.URL = safeURL(rawURL)
		service.Enabled = enabled != 0
		service.State = serviceState{Status: nullableStatus.String, ConsecutiveFailures: failures}
		if service.State.Status == "" {
			service.State.Status = "unknown"
		}
		service.State.ContainerStatus = nullableString(containerStatus)
		service.State.LastCheckedAt = nullableInt64(lastChecked)
		service.State.LastSuccessAt = nullableInt64(lastSuccess)
		service.State.LatencyMS = nullableInt64(latency)
		service.State.Error = nullableString(lastError)
		if httpStatus.Valid {
			value := int(httpStatus.Int64)
			service.State.HTTPStatus = &value
		}
		services = append(services, service)
	}
	return services, rows.Err()
}

func (a *App) hostMetrics(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	metrics := a.metrics
	a.mu.Unlock()
	if metrics.SampledAt == 0 {
		writeError(w, http.StatusServiceUnavailable, "host metrics unavailable")
		return
	}
	writeJSON(w, http.StatusOK, metrics)
}

func (a *App) hostHistory(w http.ResponseWriter, r *http.Request) {
	hours := 24
	if raw := r.URL.Query().Get("hours"); raw != "" {
		if _, err := fmt.Sscan(raw, &hours); err != nil || hours < 1 || hours > 24 {
			writeError(w, http.StatusUnprocessableEntity, "hours must be between 1 and 24")
			return
		}
	}
	rows, err := a.store.DB.QueryContext(r.Context(), `SELECT sampled_at,cpu_percent,memory_percent,disk_percent FROM host_metric_samples WHERE sampled_at>=? ORDER BY sampled_at LIMIT 1440`, nowEpoch()-int64(hours*3600))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read host history")
		return
	}
	defer rows.Close()
	samples := make([]map[string]any, 0)
	for rows.Next() {
		var at int64
		var cpu, memory, disk float64
		if err := rows.Scan(&at, &cpu, &memory, &disk); err != nil {
			writeError(w, http.StatusInternalServerError, "could not read host history")
			return
		}
		samples = append(samples, map[string]any{"sampled_at": at, "cpu_percent": cpu, "memory_percent": memory, "disk_percent": disk})
	}
	writeJSON(w, http.StatusOK, map[string]any{"hours": hours, "interval_seconds": 60, "samples": samples})
}

func (a *App) createService(w http.ResponseWriter, r *http.Request) {
	var input serviceInput
	if decodeJSON(w, r, &input) != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.validateService(&input); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	id := randomID()
	_, err := a.store.DB.ExecContext(r.Context(), `INSERT INTO monitored_services(id,name,url,interval_seconds,failure_threshold,expected_status,enabled,created_at,container_name) VALUES(?,?,?,?,?,?,?,?,?)`, id, strings.TrimSpace(input.Name), input.URL, input.IntervalSeconds, input.FailureThreshold, input.ExpectedStatus, 1, nowEpoch(), input.ContainerName)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "service name already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "could not create service")
		return
	}
	_, _ = a.store.DB.ExecContext(r.Context(), `INSERT INTO service_states(service_id,status,consecutive_failures) VALUES(?,'unknown',0)`, id)
	a.audit(r, "service.create", id, "succeeded", "")
	writeJSON(w, http.StatusCreated, map[string]string{"id": id, "name": strings.TrimSpace(input.Name)})
}

func (a *App) updateService(w http.ResponseWriter, r *http.Request) {
	var input serviceInput
	if decodeJSON(w, r, &input) != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.validateService(&input); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	enabled := 1
	if input.Enabled != nil && !*input.Enabled {
		enabled = 0
	}
	result, err := a.store.DB.ExecContext(r.Context(), `UPDATE monitored_services SET name=?,url=?,interval_seconds=?,failure_threshold=?,expected_status=?,container_name=?,enabled=? WHERE id=?`, strings.TrimSpace(input.Name), input.URL, input.IntervalSeconds, input.FailureThreshold, input.ExpectedStatus, input.ContainerName, enabled, r.PathValue("id"))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "service name already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "could not update service")
		return
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		writeError(w, http.StatusNotFound, "service not found")
		return
	}
	a.audit(r, "service.update", r.PathValue("id"), "succeeded", "")
	writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("id"), "name": strings.TrimSpace(input.Name)})
}

func (a *App) deleteService(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.getService(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "service not found")
		return
	}
	a.audit(r, "service.delete", id, "succeeded", "")
	if _, err := a.store.DB.ExecContext(r.Context(), `DELETE FROM monitored_services WHERE id=?`, id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete service")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) checkNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	service, err := a.getService(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "service not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load service")
		return
	}
	a.checkService(r.Context(), service)
	updated, err := a.getService(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read service state")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "state": updated.State})
}

func (a *App) validateService(input *serviceInput) error {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || !utf8.ValidString(input.Name) || len([]rune(input.Name)) > 120 {
		return errors.New("name must contain 1 to 120 characters")
	}
	parsed, err := url.ParseRequestURI(input.URL)
	if err != nil || parsed.Hostname() == "" || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.User != nil {
		return errors.New("only credential-free http and https URLs are supported")
	}
	if input.IntervalSeconds == 0 {
		input.IntervalSeconds = 60
	}
	if input.IntervalSeconds < 30 || input.IntervalSeconds > 86400 || input.FailureThreshold < 1 || input.FailureThreshold > 10 || input.ExpectedStatus < 100 || input.ExpectedStatus > 599 {
		return errors.New("invalid check interval, failure threshold, or expected status")
	}
	if !a.config.AllowPrivateTargets {
		hostname := strings.ToLower(parsed.Hostname())
		if strings.HasSuffix(hostname, ".local") {
			return errors.New("private targets require HAVEN_ALLOW_PRIVATE_TARGETS=true")
		}
		if ip := net.ParseIP(hostname); ip != nil && !ip.IsGlobalUnicast() || ip != nil && ip.IsPrivate() {
			return errors.New("private targets require HAVEN_ALLOW_PRIVATE_TARGETS=true")
		}
	}
	return nil
}

func (a *App) getService(ctx context.Context, id string) (monitoredService, error) {
	services, err := a.queryServices(ctx, `WHERE s.id=?`, id)
	if err != nil {
		return monitoredService{}, err
	}
	if len(services) == 0 {
		return monitoredService{}, sql.ErrNoRows
	}
	return services[0], nil
}

func safeURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host + parsed.EscapedPath()
}

func nullableString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

func nullableInt64(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	return &value.Int64
}
