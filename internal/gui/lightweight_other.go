//go:build !nogui && !darwin

package gui

import "github.com/wailsapp/wails/v3/pkg/application"

// dropWebView: closing a window ends its webview off macOS.
func dropWebView(*application.WebviewWindow) {}
