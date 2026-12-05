package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (a *App) checkDueServices(ctx context.Context) error {
	services, err := a.queryServices(ctx, `WHERE s.enabled=1`)
	if err != nil {
		return err
	}
	now := nowEpoch()
	for _, service := range services {
		if service.State.LastCheckedAt == nil || now-*service.State.LastCheckedAt >= int64(service.IntervalSeconds) {
			a.checkService(ctx, service)
		}
	}
	return nil
}

func (a *App) checkService(ctx context.Context, service monitoredService) {
	if !service.Enabled {
		return
	}
	started := time.Now()
	var httpStatus *int
	var containerStatus *string
	var checkErr error
	if service.ContainerName != nil && *service.ContainerName != "" {
		state, err := inspectContainer(ctx, *service.ContainerName)
		if err != nil {
			checkErr = err
		} else {
			containerStatus = &state
			if state != "running" {
				checkErr = errors.New("container_" + state)
			}
		}
	}
	if checkErr == nil {
		statusCode, err := probeURL(ctx, service.rawURL, a.config.AllowPrivateTargets)
		if err != nil {
			checkErr = err
		} else {
			httpStatus = &statusCode
			if statusCode != service.ExpectedStatus {
				checkErr = errors.New("unexpected HTTP status " + strconv.Itoa(statusCode))
			}
		}
	}

	checkedAt := nowEpoch()
	latency := time.Since(started).Milliseconds()
	previousStatus := service.State.Status
	statusValue, failureCount := "up", 0
	var errorValue any
	var lastSuccess any = checkedAt
	if checkErr != nil {
		failureCount = service.State.ConsecutiveFailures + 1
		statusValue = previousStatus
		errorValue = checkErr.Error()
		lastSuccess = nullableIntValue(service.State.LastSuccessAt)
		if failureCount >= service.FailureThreshold {
			statusValue = "down"
		}
	}
	_, err := a.store.DB.ExecContext(ctx, `INSERT INTO service_states(service_id,status,container_status,last_checked_at,last_success_at,consecutive_failures,last_http_status,last_latency_ms,error) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(service_id) DO UPDATE SET status=excluded.status,container_status=excluded.container_status,last_checked_at=excluded.last_checked_at,last_success_at=excluded.last_success_at,consecutive_failures=excluded.consecutive_failures,last_http_status=excluded.last_http_status,last_latency_ms=excluded.last_latency_ms,error=excluded.error`, service.ID, statusValue, containerStatus, checkedAt, lastSuccess, failureCount, httpStatus, latency, errorValue)
	if err != nil {
		log.Printf("save service check state: %v", err)
		return
	}
	_, _ = a.store.DB.ExecContext(ctx, `INSERT INTO check_events(id,service_id,checked_at,status,http_status,latency_ms,error) VALUES(?,?,?,?,?,?,?)`, randomID(), service.ID, checkedAt, statusValue, httpStatus, latency, errorValue)
	if statusValue != previousStatus && (statusValue == "down" || statusValue == "up") {
		message := "服务已恢复"
		if checkErr != nil {
			message = checkErr.Error()
		}
		_, _ = a.store.DB.ExecContext(ctx, `INSERT INTO notification_events(id,service_id,status,message,created_at) VALUES(?,?,?,?,?)`, randomID(), service.ID, statusValue, message, checkedAt)
		if a.config.BarkURL != "" && a.config.BarkKey != "" {
			title, level := "服务异常", "active"
			if statusValue == "up" {
				title, level = "服务恢复", "passive"
			}
			go a.sendBark(title, service.Name+": "+message, level)
		}
	}
}

func nullableIntValue(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func probeURL(ctx context.Context, raw string, allowPrivate bool) (int, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return 0, errors.New("invalid service URL")
	}
	port := parsed.Port()
	if port == "" {
		port = "80"
		if parsed.Scheme == "https" {
			port = "443"
		}
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, parsed.Hostname())
	if err != nil || len(addresses) == 0 {
		return 0, errors.New("DNS lookup failed")
	}
	var ip net.IP
	for _, address := range addresses {
		if !allowPrivate && (!address.IP.IsGlobalUnicast() || address.IP.IsPrivate()) {
			return 0, errors.New("target resolves to a private address")
		}
		if ip == nil {
			ip = address.IP
		}
	}
	transport := &http.Transport{DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(dialCtx, "tcp", net.JoinHostPort(ip.String(), port))
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return 0, errors.New("invalid service URL")
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, errors.New("endpoint request failed")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024))
	return response.StatusCode, nil
}

func inspectContainer(ctx context.Context, name string) (string, error) {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", "/var/run/docker.sock")
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+url.PathEscape(name)+"/json", nil)
	if err != nil {
		return "unknown", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "unknown", errors.New("Docker Engine API unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return "missing", nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "unknown", errors.New("Docker Engine API returned an error")
	}
	var body struct {
		State struct {
			Status string `json:"Status"`
			Health *struct {
				Status string `json:"Status"`
			} `json:"Health"`
		} `json:"State"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body); err != nil {
		return "unknown", err
	}
	if body.State.Health != nil && body.State.Health.Status == "unhealthy" {
		return "unhealthy", nil
	}
	return body.State.Status, nil
}

func (a *App) sendBark(title, message, level string) {
	if _, err := a.sendBarkRequest(context.Background(), title, message, level); err != nil {
		log.Printf("Bark notification: %v", err)
	}
}

func (a *App) sendBarkRequest(parent context.Context, title, message, level string) (string, error) {
	if strings.TrimSpace(a.config.BarkURL) == "" || strings.TrimSpace(a.config.BarkKey) == "" {
		return "", errors.New("Bark is not configured")
	}
	endpoint := strings.TrimRight(a.config.BarkURL, "/") + "/push"
	payload := map[string]string{
		"device_key": a.config.BarkKey,
		"title":      title,
		"body":       message,
		"group":      "Haven",
		"level":      level,
	}
	if a.config.BarkIconURL != "" {
		payload["icon"] = a.config.BarkIconURL
	}
	body, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return "", errors.New("could not create Bark request")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", errors.New("Bark request failed")
	}
	defer response.Body.Close()
	responseBody, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if readErr != nil {
		return "", errors.New("could not read Bark response")
	}
	var result struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		detail := strings.TrimSpace(string(responseBody))
		if detail == "" {
			return "", fmt.Errorf("Bark returned HTTP %d", response.StatusCode)
		}
		return "", fmt.Errorf("Bark returned HTTP %d: %s", response.StatusCode, detail)
	}
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return "", errors.New("Bark returned an invalid response")
	}
	if result.Code != 0 && result.Code != http.StatusOK {
		return "", fmt.Errorf("Bark rejected the notification (code %d)", result.Code)
	}
	return result.Message, nil
}
