package app

import (
	"encoding/json"
	"io"
	"net/http"
)

type handler func(http.ResponseWriter, *http.Request)

func (a *App) requireSession(next handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, err := r.Cookie("haven_session")
		if err != nil || token.Value == "" {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		var expiresAt int64
		err = a.store.DB.QueryRowContext(r.Context(), `SELECT expires_at FROM auth_sessions WHERE token_hash=?`, tokenHash(token.Value)).Scan(&expiresAt)
		if err != nil || expiresAt <= nowEpoch() {
			writeError(w, http.StatusUnauthorized, "session expired")
			return
		}
		next(w, r)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errInvalidJSON
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if value != nil {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

var errInvalidJSON = &json.SyntaxError{}
