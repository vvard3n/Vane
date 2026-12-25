//go:build !nogui && darwin

package gui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework CoreServices
#import <Cocoa/Cocoa.h>
#import <CoreServices/CoreServices.h>

extern void goVaneQuitConfirmResult(int confirmed);

static int isSystemShutdownEvent(void) {
	NSAppleEventDescriptor *ev = [[NSAppleEventManager sharedAppleEventManager] currentAppleEvent];
	if (ev == nil) return 0;
	NSAppleEventDescriptor *reasonDesc = [ev attributeDescriptorForKeyword:'why?'];
	if (reasonDesc == nil) return 0;
	OSType reason = [reasonDesc enumCodeValue];
	return (reason == kAELogOut || reason == kAEReallyLogOut || reason == kAERestart || reason == kAEShutDown) ? 1 : 0;
}

static void showQuitConfirmAlert(void *mainWinPtr, const char *title, const char *msg, const char *quitLbl, const char *cancelLbl) {
	NSWindow *win = (NSWindow *)mainWinPtr;
	if (win != nil && win.isVisible && !win.isMiniaturized) {
		[win retain];
	} else {
		win = nil;
	}
	void *retainedWin = (void *)win;
	NSString *nsTitle = title ? [[NSString alloc] initWithUTF8String:title] : [@"退出 Vane?" retain];
	NSString *nsMsg = msg ? [[NSString alloc] initWithUTF8String:msg] : [@"活动的连接将会被强制打断。" retain];
	NSString *nsQuit = quitLbl ? [[NSString alloc] initWithUTF8String:quitLbl] : [@"退出" retain];
	NSString *nsCancel = cancelLbl ? [[NSString alloc] initWithUTF8String:cancelLbl] : [@"取消" retain];
	dispatch_async(dispatch_get_main_queue(), ^{
		NSWindow *targetWin = (NSWindow *)retainedWin;
		NSAlert *alert = [[NSAlert alloc] init];
		alert.alertStyle = NSAlertStyleInformational;
		alert.messageText = nsTitle;
		alert.informativeText = nsMsg;
		NSButton *quitBtn = [alert addButtonWithTitle:nsQuit];
		quitBtn.keyEquivalent = @"\r";
		NSButton *cancelBtn = [alert addButtonWithTitle:nsCancel];
		cancelBtn.keyEquivalent = @"\033";
		[nsTitle release];
		[nsMsg release];
		[nsQuit release];
		[nsCancel release];

		[NSApp activateIgnoringOtherApps:YES];
		if (targetWin != nil && targetWin.isVisible && !targetWin.isMiniaturized) {
			[targetWin makeKeyAndOrderFront:nil];
			void *rawAlert = (void *)alert;
			[alert beginSheetModalForWindow:targetWin completionHandler:^(NSModalResponse resp) {
				int ok = (resp == NSAlertFirstButtonReturn) ? 1 : 0;
				[(NSAlert *)rawAlert release];
				goVaneQuitConfirmResult(ok);
			}];
		} else {
			NSModalResponse resp = [alert runModal];
			int ok = (resp == NSAlertFirstButtonReturn) ? 1 : 0;
			[alert release];
			goVaneQuitConfirmResult(ok);
		}
		if (targetWin != nil) {
			[targetWin release];
		}
	});
}
*/
import "C"

import (
	"sync"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	quitConfirmMu sync.Mutex
	quitConfirmFn func(bool)
)

//export goVaneQuitConfirmResult
func goVaneQuitConfirmResult(confirmed C.int) {
	quitConfirmMu.Lock()
	fn := quitConfirmFn
	quitConfirmFn = nil
	quitConfirmMu.Unlock()
	if fn != nil {
		fn(confirmed != 0)
	}
}

func isSystemShutdownQuit() bool {
	return C.isSystemShutdownEvent() != 0
}

func promptQuitConfirm(_ *application.App, mainWin *application.WebviewWindow, lang string, onResult func(confirmed bool)) {
	quitConfirmMu.Lock()
	quitConfirmFn = onResult
	quitConfirmMu.Unlock()
	var p unsafe.Pointer
	if mainWin != nil {
		p = mainWin.NativeWindow()
	}
	title, msg, quitLbl, cancelLbl := "退出 Vane?", "活动的连接将会被强制打断。", "退出", "取消"
	if lang == "en" {
		title, msg, quitLbl, cancelLbl = "Quit Vane?", "Active connections will be interrupted.", "Quit", "Cancel"
	}
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	cMsg := C.CString(msg)
	defer C.free(unsafe.Pointer(cMsg))
	cQuit := C.CString(quitLbl)
	defer C.free(unsafe.Pointer(cQuit))
	cCancel := C.CString(cancelLbl)
	defer C.free(unsafe.Pointer(cCancel))
	C.showQuitConfirmAlert(p, cTitle, cMsg, cQuit, cCancel)
}
