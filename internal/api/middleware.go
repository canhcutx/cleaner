package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

const (
	cspHeaderValue   = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'"
	maxJSONBodyBytes = 1 << 20 // 1 MiB
)

type apiErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", cspHeaderValue)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) originHostMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowedHost := s.getAllowedHost()
		origin := strings.TrimSpace(r.Header.Get("Origin"))

		if allowedHost != "" {
			if !strings.EqualFold(strings.TrimSpace(r.Host), allowedHost) {
				writeError(w, http.StatusForbidden, "forbidden_origin", "unexpected Host header")
				return
			}
			if origin != "" && !strings.EqualFold(origin, "http://"+allowedHost) {
				writeError(w, http.StatusForbidden, "forbidden_origin", "cross-origin request rejected")
				return
			}
		} else if origin != "" {
			if !isAllowedLoopbackOrigin(origin, r.Host) {
				writeError(w, http.StatusForbidden, "forbidden_origin", "cross-origin request rejected")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func isAllowedLoopbackOrigin(origin, reqHost string) bool {
	u, err := url.Parse(origin)
	if err != nil || !strings.EqualFold(u.Scheme, "http") || u.Host == "" {
		return false
	}
	if u.Path != "" && u.Path != "/" {
		return false
	}
	if u.Hostname() != "127.0.0.1" {
		return false
	}
	// If the request itself targets a loopback Host header, enforce exact host:port parity.
	if trimmedHost := strings.TrimSpace(reqHost); trimmedHost != "" {
		if parsedReq, parseErr := url.Parse("http://" + trimmedHost); parseErr == nil && parsedReq.Hostname() == "127.0.0.1" {
			return strings.EqualFold(u.Host, trimmedHost)
		}
	}
	return true
}

func (s *Server) apiAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		provided := r.Header.Get("X-Mole-Token")
		if provided == "" && isAllowedSSETokenRoute(r) {
			provided = r.URL.Query().Get("token")
		}

		if len(provided) != len(s.token) ||
			subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid authentication token")
			return
		}

		if isMutatingMethod(r.Method) {
			ct := strings.TrimSpace(r.Header.Get("Content-Type"))
			if ct != "" {
				mediaType, _, err := mime.ParseMediaType(ct)
				if err != nil || mediaType != "application/json" {
					writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
					return
				}
			} else if r.ContentLength > 0 {
				writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func isAllowedSSETokenRoute(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	p := r.URL.Path
	if p == "/api/status/stream" {
		return true
	}
	if strings.HasPrefix(p, "/api/jobs/") && strings.HasSuffix(p, "/stream") {
		jobID := strings.TrimSuffix(strings.TrimPrefix(p, "/api/jobs/"), "/stream")
		return jobID != "" && !strings.Contains(jobID, "/")
	}
	return false
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal_error","message":"failed to encode JSON response"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeRawJSON(w http.ResponseWriter, status int, raw json.RawMessage) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiErrorResponse{
		Error:   code,
		Message: message,
	})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, required bool) bool {
	if r.Body == nil {
		if required {
			writeError(w, http.StatusBadRequest, "bad_request", "request body is required")
			return false
		}
		return true
	}

	limited := http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	raw, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 1 MiB limit")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad_request", "failed to read request body")
		return false
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		if required {
			writeError(w, http.StatusBadRequest, "bad_request", "request body is required")
			return false
		}
		return true
	}
	if bytes.Equal(trimmed, []byte("null")) {
		if required {
			writeError(w, http.StatusBadRequest, "bad_request", "JSON body must not be null")
			return false
		}
		return true
	}

	if strings.TrimSpace(r.Header.Get("Content-Type")) == "" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON request body")
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "bad_request", "unexpected trailing data after JSON body")
		return false
	}
	return true
}
