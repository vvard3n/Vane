//go:build !windows && !nogui

package gui

import "github.com/wailsapp/wails/v3/pkg/application"

// lowWhileHidden: WebView2's memory target has no counterpart on WKWebView or WebKitGTK.
func lowWhileHidden(*application.WebviewWindow) {}
