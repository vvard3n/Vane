//go:build !nogui && darwin

package gui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

static WKWebView *findWebView(NSView *v) {
	if ([v isKindOfClass:[WKWebView class]]) return (WKWebView *)v;
	for (NSView *s in v.subviews) {
		WKWebView *w = findWebView(s);
		if (w) return w;
	}
	return nil;
}

// dropWebView detaches the window's WKWebView on the main thread before Close.
// Closing a Wails window alone keeps the WKWebView and its WebContent process
// alive. Clear the window's webView pointer first (Wails' dealloc reads it),
// then release delegates, script handlers, and superview so the process exits.
static void dropWebView(void *win) {
	NSWindow *w = (NSWindow *)win;
	WKWebView *web = findWebView(w.contentView);
	if (!web) return;
	if ([w respondsToSelector:@selector(setWebView:)]) [w performSelector:@selector(setWebView:) withObject:nil];
	[web stopLoading];
	web.navigationDelegate = nil;
	web.UIDelegate = nil;
	[web.configuration.userContentController removeAllScriptMessageHandlers];
	[web removeFromSuperview];
}
*/
import "C"

import "github.com/wailsapp/wails/v3/pkg/application"

// dropWebView tears down w's WKWebView before w.Close(); must run on the main thread.
func dropWebView(w *application.WebviewWindow) {
	if w == nil {
		return
	}
	if p := w.NativeWindow(); p != nil {
		C.dropWebView(p)
	}
}
