package api

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"vane/internal/config"
	"vane/internal/netif"
	"vane/internal/tunnel"
)

// Server exposes the local control API for the Wails v3 desktop and web UI.
type Server struct {
	mgr   *tunnel.Manager
	token string
	mux   *http.ServeMux
}

func NewServer(mgr *tunnel.Manager, token string) *Server {
	s := &Server{
		mgr:   mgr,
		token: token,
		mux:   http.NewServeMux(),
	}
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/status", s.auth(s.handleStatus))
	s.mux.HandleFunc("/api/config", s.auth(s.handleConfig))
	s.mux.HandleFunc("/api/profiles/activate", s.auth(s.handleActivateProfile))
	s.mux.HandleFunc("/api/profiles/connect", s.auth(s.handleConnectProfile))
	s.mux.HandleFunc("/api/profiles/disconnect", s.auth(s.handleDisconnectProfile))
	s.mux.HandleFunc("/api/profiles/password", s.auth(s.handleUpdatePassword))
	s.mux.HandleFunc("/api/connect", s.auth(s.handleConnect))
	s.mux.HandleFunc("/api/disconnect", s.auth(s.handleDisconnect))
	s.mux.HandleFunc("/api/interfaces", s.auth(s.handleInterfaces))
	s.mux.HandleFunc("/api/logs", s.auth(s.handleLogs))
	s.mux.HandleFunc("/api/logs/clear", s.auth(s.handleLogsClear))
	s.mux.HandleFunc("/api/stats/reset", s.auth(s.handleStatsReset))
	s.mux.HandleFunc("/api/proxy-config", s.auth(s.handleProxyConfig))
	s.mux.HandleFunc("/api/rulesets", s.auth(s.handleRuleSets))
	s.mux.HandleFunc("/api/rulesets/refresh", s.auth(s.handleRuleSetsRefresh))
	s.mux.HandleFunc("/api/rules/hits/reset", s.auth(s.handleRuleHitsReset))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.mgr.Status())
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.mgr.Config())
	case http.MethodPut, http.MethodPost:
		var cfg config.Config
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		if err := s.mgr.UpdateConfig(cfg); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.mgr.Config())
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleActivateProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID        string `json:"id"`
		Reconnect bool   `json:"reconnect"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := s.mgr.ActivateProfile(req.ID, req.Reconnect); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.mgr.Config(),
		"status": s.mgr.Status(),
	})
}

func (s *Server) handleConnectProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID        string `json:"id"`
		Reconnect bool   `json:"reconnect"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := s.mgr.ConnectProfile(req.ID, req.Reconnect); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.mgr.Config(),
		"status": s.mgr.Status(),
	})
}

func (s *Server) handleDisconnectProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := s.mgr.DisconnectProfile(req.ID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.mgr.Config(),
		"status": s.mgr.Status(),
	})
}

func (s *Server) handleUpdatePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ID        string `json:"id"`
		Password  string `json:"password"`
		Reconnect bool   `json:"reconnect"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := s.mgr.UpdatePassword(req.ID, req.Password, req.Reconnect); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.mgr.Config(),
		"status": s.mgr.Status(),
	})
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := s.mgr.Connect(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.mgr.Status())
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.mgr.Disconnect()
	writeJSON(w, http.StatusOK, s.mgr.Status())
}

func (s *Server) handleInterfaces(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	list, err := netif.ListInterfaces()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var since int64
	if raw := r.URL.Query().Get("since"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			since = v
		}
	}
	writeJSON(w, http.StatusOK, s.mgr.LogBuffer().Entries(since))
}

func (s *Server) handleLogsClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.mgr.LogBuffer().Clear()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStatsReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.mgr.ResetStats()
	writeJSON(w, http.StatusOK, s.mgr.Status())
}

func (s *Server) handleRuleHitsReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.mgr.ResetRuleHits()
	writeJSON(w, http.StatusOK, s.mgr.Status())
}

func (s *Server) handleProxyConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"snippet":      s.mgr.ProxySnippet(),
		"yaml_snippet": s.mgr.ProxySnippetYAML(),
	})
}

func (s *Server) handleRuleSets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rulesets": s.mgr.RuleSetStatuses(),
	})
}

func (s *Server) handleRuleSetsRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		URL   string `json:"url"`
		Force *bool  `json:"force"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err.Error() != "EOF" {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
	}
	force := true
	if req.Force != nil {
		force = *req.Force
	}
	statuses, errs, err := s.mgr.RefreshRuleSets(r.Context(), req.URL, force)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rulesets": statuses,
		"errors":   errs,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
