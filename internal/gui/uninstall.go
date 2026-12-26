package gui

import (
	"errors"
	"net/http"

	"vane/internal/applog"
	"vane/internal/tunnel"
	"vane/internal/uninstall"
)

var (
	uninstallSystemFn = uninstall.System
	uninstallDataFn   = uninstall.DataAfterExit
	uninstallStopLog  = applog.Stop
)

func registerUninstallRoutes(mux *http.ServeMux, mgr *tunnel.Manager, host Host) {
	refuseWeb := func(w http.ResponseWriter) bool {
		if host.Mode() == "web" {
			writeUIError(w, http.StatusForbidden, "Vane cannot be uninstalled from a remote browser; run `vane uninstall` on the host")
			return true
		}
		return false
	}

	mux.HandleFunc("/api/ui/uninstall", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if refuseWeb(w) {
			return
		}
		if mgr != nil {
			mgr.Disconnect()
		}
		rep := &uninstall.Report{}
		uninstallSystemFn(rep)
		writeUIJSON(w, http.StatusOK, map[string]any{
			"system":     rep.System,
			"data_paths": uninstall.Folders(),
			"failed":     rep.Failed(),
			"says":       rep.Says(),
		})
	})

	mux.HandleFunc("/api/ui/uninstall/finish", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if refuseWeb(w) {
			return
		}
		uninstallStopLog()
		if err := uninstallDataFn(); err != nil {
			writeUIError(w, http.StatusInternalServerError, errors.New("failed to schedule data removal: "+err.Error()).Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		go host.QuitImmediate()
	})
}
