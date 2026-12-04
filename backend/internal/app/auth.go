package app

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/Flint-lab-art/Haven/backend/internal/auth"
)

type codeInput struct {
	Code      string `json:"code"`
	InitToken string `json:"init_token"`
}

type initInput struct {
	InitToken string `json:"init_token"`
}

func (a *App) authSetup(w http.ResponseWriter, r *http.Request) {
	var enabled bool
	err := a.store.DB.QueryRowContext(r.Context(), `SELECT enabled FROM auth_state WHERE id=1`).Scan(&enabled)
	if err != nil && err != sql.ErrNoRows {
		writeError(w, http.StatusInternalServerError, "could not read authentication state")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"setup_required": err == sql.ErrNoRows || !enabled})
}

func (a *App) authEnrollment(w http.ResponseWriter, r *http.Request) {
	var input initInput
	if decodeJSON(w, r, &input) != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !a.validInitToken(input.InitToken) {
		writeError(w, http.StatusForbidden, "invalid initialization token")
		return
	}
	var enabled bool
	var pending sql.NullString
	err := a.store.DB.QueryRowContext(r.Context(), `SELECT enabled,pending_secret FROM auth_state WHERE id=1`).Scan(&enabled, &pending)
	if err == nil && enabled {
		writeError(w, http.StatusConflict, "authentication already configured")
		return
	}
	if err != nil && err != sql.ErrNoRows {
		writeError(w, http.StatusInternalServerError, "could not read authentication state")
		return
	}
	secret := ""
	if pending.Valid && pending.String != "" {
		secret, err = auth.FernetDecrypt(a.config.TOTPEncryptionKey, pending.String)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "TOTP data cannot be decrypted; verify HAVEN_TOTP_ENCRYPTION_KEY")
			return
		}
	} else {
		secret, err = auth.NewTOTPSecret()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not create TOTP secret")
			return
		}
	}
	ciphertext, err := auth.FernetEncrypt(a.config.TOTPEncryptionKey, secret)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "TOTP encryption key is not configured")
		return
	}
	_, err = a.store.DB.ExecContext(r.Context(), `INSERT INTO auth_state(id,enabled,last_accepted_step,pending_secret,failed_attempts,locked_until) VALUES(1,0,0,?,0,0) ON CONFLICT(id) DO UPDATE SET pending_secret=excluded.pending_secret`, ciphertext)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save TOTP setup")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "otpauth_uri": auth.TOTPURI(secret)})
}

func (a *App) authConfigure(w http.ResponseWriter, r *http.Request) {
	var input codeInput
	if decodeJSON(w, r, &input) != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !a.validInitToken(input.InitToken) {
		writeError(w, http.StatusForbidden, "valid initialization token required")
		return
	}
	var enabled bool
	var pending string
	err := a.store.DB.QueryRowContext(r.Context(), `SELECT enabled,pending_secret FROM auth_state WHERE id=1`).Scan(&enabled, &pending)
	if err == sql.ErrNoRows || pending == "" {
		writeError(w, http.StatusConflict, "generate an enrollment secret first")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read TOTP setup")
		return
	}
	if enabled {
		writeError(w, http.StatusConflict, "authentication already configured")
		return
	}
	secret, err := auth.FernetDecrypt(a.config.TOTPEncryptionKey, pending)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "TOTP data cannot be decrypted; verify HAVEN_TOTP_ENCRYPTION_KEY")
		return
	}
	step, valid := auth.TOTPMatch(secret, input.Code, time.Now(), -1)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid TOTP code")
		return
	}
	result, err := a.store.DB.ExecContext(r.Context(), `UPDATE auth_state SET totp_secret=pending_secret,pending_secret=NULL,enabled=1,last_accepted_step=? WHERE id=1 AND enabled=0`, step)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not complete TOTP setup")
		return
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		writeError(w, http.StatusConflict, "authentication already configured")
		return
	}
	a.audit(r, "auth.setup", "", "succeeded", "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "configured"})
}

func (a *App) authLogin(w http.ResponseWriter, r *http.Request) {
	var input codeInput
	if decodeJSON(w, r, &input) != nil || len(input.Code) != 6 {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var encrypted string
	var enabled bool
	var lastStep int64
	var failed int
	var lockedUntil int64
	err := a.store.DB.QueryRowContext(r.Context(), `SELECT totp_secret,enabled,last_accepted_step,failed_attempts,locked_until FROM auth_state WHERE id=1`).Scan(&encrypted, &enabled, &lastStep, &failed, &lockedUntil)
	if err == sql.ErrNoRows || !enabled || encrypted == "" {
		writeError(w, http.StatusConflict, "TOTP setup required")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read authentication state")
		return
	}
	if lockedUntil > nowEpoch() {
		writeError(w, http.StatusTooManyRequests, "too many attempts; try again later")
		return
	}
	secret, err := auth.FernetDecrypt(a.config.TOTPEncryptionKey, encrypted)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "TOTP data cannot be decrypted; verify HAVEN_TOTP_ENCRYPTION_KEY")
		return
	}
	step, valid := auth.TOTPMatch(secret, input.Code, time.Now(), lastStep)
	if !valid {
		failed++
		if failed >= 5 {
			failed, lockedUntil = 0, nowEpoch()+300
		}
		_, _ = a.store.DB.ExecContext(r.Context(), `UPDATE auth_state SET failed_attempts=?,locked_until=? WHERE id=1`, failed, lockedUntil)
		writeError(w, http.StatusUnauthorized, "invalid code")
		return
	}
	rawToken, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	_, err = a.store.DB.ExecContext(r.Context(), `UPDATE auth_state SET last_accepted_step=?,failed_attempts=0,locked_until=0 WHERE id=1`, step)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not update authentication state")
		return
	}
	_, err = a.store.DB.ExecContext(r.Context(), `INSERT INTO auth_sessions(id,token_hash,expires_at,created_at) VALUES(?,?,?,?)`, randomID(), tokenHash(rawToken), nowEpoch()+int64(a.config.SessionTTLHours*3600), nowEpoch())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "haven_session", Value: rawToken, Path: "/", HttpOnly: true, Secure: a.config.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: a.config.SessionTTLHours * 3600})
	writeJSON(w, http.StatusOK, map[string]string{"status": "authenticated"})
}

func (a *App) authLogout(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if cookie, err := r.Cookie("haven_session"); err == nil {
		_, _ = a.store.DB.ExecContext(r.Context(), `DELETE FROM auth_sessions WHERE token_hash=?`, tokenHash(cookie.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: "haven_session", Value: "", Path: "/", HttpOnly: true, Secure: a.config.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) validInitToken(value string) bool {
	return a.config.AuthInitToken != "" && subtle.ConstantTimeCompare([]byte(a.config.AuthInitToken), []byte(value)) == 1
}

func randomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func tokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func randomID() string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
}

func nowEpoch() int64 { return time.Now().Unix() }

func (a *App) authorized(r *http.Request) bool {
	cookie, err := r.Cookie("haven_session")
	if err != nil || cookie.Value == "" {
		return false
	}
	var expires int64
	err = a.store.DB.QueryRowContext(r.Context(), `SELECT expires_at FROM auth_sessions WHERE token_hash=?`, tokenHash(cookie.Value)).Scan(&expires)
	return err == nil && expires > nowEpoch()
}

func (a *App) audit(r *http.Request, action, target, outcome, details string) {
	_, _ = a.store.DB.ExecContext(r.Context(), `INSERT INTO operation_audit(id,action,target_id,outcome,created_at,details) VALUES(?,?,?,?,?,?)`, randomID(), action, nullableDBString(target), outcome, nowEpoch(), nullableDBString(details))
}

func nullableDBString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
