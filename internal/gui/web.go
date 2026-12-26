package gui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"vane/internal/config"
	"vane/internal/tunnel"
	"vane/internal/update"
)

type webHost struct {
	quitCh chan struct{}
}

func (w *webHost) Mode() string          { return "web" }
func (w *webHost) ShowMain(string)       {}
func (w *webHost) HidePanel()            {}
func (w *webHost) FitPanel(int)          {}
func (w *webHost) Copy(string) bool      { return false }
func (w *webHost) Paste() (string, bool) { return "", false }
func (w *webHost) PickCertFile() (string, error) {
	return "", errors.New("browser mode does not support native file picker")
}
func (w *webHost) AlwaysOnTop() bool        { return false }
func (w *webHost) SetAlwaysOnTop(bool) bool { return false }
func (w *webHost) SyncPrefs(config.Config)  {}
func (w *webHost) WindowAction(string)      {}
func (w *webHost) Quit() {
	select {
	case <-w.quitCh:
	default:
		close(w.quitCh)
	}
}
func (w *webHost) QuitImmediate() { w.Quit() }
func (w *webHost) Restart()       {}
func (w *webHost) OpenConfigDir() error {
	return errors.New("browser mode does not support opening local folders")
}
func (w *webHost) OpenLogDir() error {
	return errors.New("browser mode does not support opening local folders")
}
func (w *webHost) OpenURL(string) error {
	return errors.New("browser mode does not support opening system URLs")
}

// RunWeb serves the exact same HTML/CSS/JS UI and JSON API over HTTP for
// headless Linux servers, Docker containers, or browser access.
func RunWeb(mgr *tunnel.Manager, addr, version string) error {
	update.CleanupOld()
	if addr == "" {
		addr = "127.0.0.1:10809"
	}
	host := &webHost{quitCh: make(chan struct{})}
	updater := newAppUpdaterWith(
		version,
		mgr.Config,
		func() (int64, time.Time) {
			st := mgr.Status()
			return st.Proxy.ActiveConns, time.Time{}
		},
		nil,
	)
	updater.SetConfigDir(filepath.Dir(mgr.ConfigPath()))
	updater.Start()
	defer updater.Stop()
	handler := NewHandlerWithUpdater(mgr, host, version, updater)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen web UI %s: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	fmt.Printf("Vane Web UI listening at http://%s\n", ln.Addr().String())
	_ = os.Stdout.Sync()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigCh:
	case <-host.quitCh:
	case err := <-errCh:
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	return nil
}
