//go:build !nogui && darwin

package gui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework QuartzCore -framework WebKit
#import <Cocoa/Cocoa.h>
#import <QuartzCore/QuartzCore.h>
#import <WebKit/WebKit.h>
#import <crt_externs.h>
#import <mach-o/loader.h>
#import <objc/message.h>
#import <objc/runtime.h>

static const NSWindowButton lightKinds[3] = {NSWindowCloseButton, NSWindowMiniaturizeButton, NSWindowZoomButton};

@interface BridgeLights : NSObject {
@public
	NSWindow *win;
	CGFloat height;
	CGFloat x[3], top[3];
	BOOL busy, pending;
}
@end

@implementation BridgeLights
- (void)apply {
	if (busy || win == nil || (win.styleMask & NSWindowStyleMaskFullScreen)) return;
	NSView *bar = [win standardWindowButton:NSWindowCloseButton].superview;
	NSView *box = bar.superview;
	NSView *frame = box.superview;
	if (frame == nil) return;
	busy = YES;
	BOOL moved = NO;
	NSRect f = box.frame;
	NSRect want = NSMakeRect(f.origin.x, frame.isFlipped ? 0 : NSHeight(frame.bounds) - height, f.size.width, height);
	if (!NSEqualRects(f, want)) {
		box.frame = want;
		moved = YES;
	}
	for (int i = 0; i < 3; i++) {
		NSButton *b = [win standardWindowButton:lightKinds[i]];
		if (b.superview != bar) continue;
		NSAutoresizingMaskOptions keepTop = bar.isFlipped ? NSViewMaxYMargin : NSViewMinYMargin;
		if (b.autoresizingMask != keepTop) b.autoresizingMask = keepTop;
		NSPoint o = NSMakePoint(x[i], bar.isFlipped ? top[i] : NSHeight(bar.bounds) - top[i] - NSHeight(b.frame));
		if (!NSEqualPoints(b.frame.origin, o)) {
			[b setFrameOrigin:o];
			moved = YES;
		}
	}
	if (moved && !frame.inLiveResize) [frame viewDidEndLiveResize];
	busy = NO;
}
- (void)later {
	if (pending) return;
	pending = YES;
	CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
		pending = NO;
		[self apply];
	});
	CFRunLoopWakeUp(CFRunLoopGetMain());
}
- (void)changed:(NSNotification *)n { if (!busy) [self later]; }
- (void)resized:(NSNotification *)n { [self apply]; [self later]; }
- (void)closing:(NSNotification *)n {
	[[NSNotificationCenter defaultCenter] removeObserver:self];
	win = nil;
}
- (void)dealloc {
	[[NSNotificationCenter defaultCenter] removeObserver:self];
	[super dealloc];
}
@end

static char lightsKey;

static BOOL designOf26(void) {
	if (![NSProcessInfo.processInfo isOperatingSystemAtLeastVersion:(NSOperatingSystemVersion){26, 0, 0}]) return NO;
	id compat = [NSBundle.mainBundle objectForInfoDictionaryKey:@"UIDesignRequiresCompatibility"];
	if ([compat respondsToSelector:@selector(boolValue)] && [compat boolValue]) return NO;
	const struct mach_header_64 *h = _NSGetMachExecuteHeader();
	const struct load_command *c = (const struct load_command *)(h + 1);
	for (uint32_t i = 0; i < h->ncmds; i++, c = (const struct load_command *)((const char *)c + c->cmdsize)) {
		if (c->cmd == LC_BUILD_VERSION) return ((const struct build_version_command *)c)->sdk >= 0x1A0000;
		if (c->cmd == LC_VERSION_MIN_MACOSX) return ((const struct version_min_command *)c)->sdk >= 0x1A0000;
	}
	return NO;
}

static CGFloat cornerRadiusOf(NSWindow *w) {
	SEL s = sel_registerName("_cornerRadius");
	if (![w respondsToSelector:s]) return -1;
	return ((CGFloat (*)(id, SEL))objc_msgSend)(w, s);
}

static BOOL toolbarRounder(NSWindow *w) {
	NSWindow *plain = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 400, 300) styleMask:w.styleMask
		backing:NSBackingStoreBuffered defer:YES];
	plain.titlebarAppearsTransparent = w.titlebarAppearsTransparent;
	plain.titleVisibility = w.titleVisibility;
	CGFloat r = cornerRadiusOf(w), pr = cornerRadiusOf(plain);
	[plain release];
	return r < 0 || pr < 0 || r - pr >= 0.5;
}

static void insetLights(void *p) {
	NSWindow *w = (NSWindow *)p;
	if (!designOf26()) {
		if (w.toolbar != nil && w.toolbarStyle != NSWindowToolbarStyleUnified) w.toolbarStyle = NSWindowToolbarStyleUnified;
		return;
	}
	if (w.toolbar == nil || objc_getAssociatedObject(w, &lightsKey) != nil) return;
	if (!toolbarRounder(w)) return;
	if (w.windowTitlebarLayoutDirection == NSUserInterfaceLayoutDirectionRightToLeft) return;
	NSView *bar = [w standardWindowButton:NSWindowCloseButton].superview;
	NSView *box = bar.superview;
	NSView *frame = box.superview;
	if (frame == nil) return;
	[frame layoutSubtreeIfNeeded];
	BridgeLights *l = [[[BridgeLights alloc] init] autorelease];
	l->win = w;
	l->height = NSHeight(box.frame);
	NSView *views[5] = {box, bar};
	for (int i = 0; i < 3; i++) {
		NSButton *b = [w standardWindowButton:lightKinds[i]];
		if (b == nil || b.superview != bar) return;
		l->x[i] = b.frame.origin.x;
		l->top[i] = bar.isFlipped ? NSMinY(b.frame) : NSHeight(bar.bounds) - NSMaxY(b.frame);
		views[2 + i] = b;
	}
	objc_setAssociatedObject(w, &lightsKey, l, OBJC_ASSOCIATION_RETAIN);
	NSNotificationCenter *nc = [NSNotificationCenter defaultCenter];
	for (int i = 0; i < 5; i++) {
		views[i].postsFrameChangedNotifications = YES;
		[nc addObserver:l selector:@selector(changed:) name:NSViewFrameDidChangeNotification object:views[i]];
	}
	[nc addObserver:l selector:@selector(resized:) name:NSWindowDidResizeNotification object:w];
	[nc addObserver:l selector:@selector(closing:) name:NSWindowWillCloseNotification object:w];
	w.toolbar = nil;
	[l apply];
}

static void solidFrame(void *p) {
	NSWindow *w = (NSWindow *)p;
	if (w.isOpaque || !(w.styleMask & NSWindowStyleMaskTitled)) return;
	w.backgroundColor = [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *a) {
		BOOL dark = [[a bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]] isEqualToString:NSAppearanceNameDarkAqua];
		return dark ? [NSColor colorWithSRGBRed:0x1a/255.0 green:0x1a/255.0 blue:0x1e/255.0 alpha:1]
			: [NSColor colorWithSRGBRed:0xf4/255.0 green:0xf4/255.0 blue:0xf6/255.0 alpha:1];
	}];
	w.opaque = YES;
	[w invalidateShadow];
}

static void quietToolbar(void *p) {
	NSToolbar *t = ((NSWindow *)p).toolbar;
	if (t == nil) return;
	t.allowsUserCustomization = NO;
	SEL s = sel_registerName("setAllowsDisplayModeCustomization:");
	if ([t respondsToSelector:s]) ((void (*)(id, SEL, BOOL))objc_msgSend)(t, s, NO);
	s = sel_registerName("_setWantsToolbarContextMenu:");
	if ([t respondsToSelector:s]) ((void (*)(id, SEL, BOOL))objc_msgSend)(t, s, NO);
}

static void setPageZoom(void *w, double z) {
	NSWindow *win = (NSWindow *)w;
	dispatch_async(dispatch_get_main_queue(), ^{
		if (![win respondsToSelector:@selector(webView)]) return;
		id web = [win performSelector:@selector(webView)];
		if (![web isKindOfClass:[WKWebView class]]) return;
		if (@available(macOS 11.0, *)) {
			((WKWebView *)web).pageZoom = z;
		}
	});
}

static void glidePanelHeight(void *w, int width, int height) {
	NSWindow *win = (NSWindow *)w;
	dispatch_async(dispatch_get_main_queue(), ^{
		NSRect f = win.frame;
		NSRect to = NSMakeRect(f.origin.x, NSMaxY(f) - height, width, height);
		[NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
			ctx.duration = 0.16;
			ctx.timingFunction = [CAMediaTimingFunction functionWithControlPoints:0.23 :1.0 :0.32 :1.0];
			ctx.allowsImplicitAnimation = YES;
			[[win animator] setFrame:to display:YES];
		} completionHandler:nil];
	});
}

static int windowIsOpen(void *w) {
	if (w == nil) return 0;
	NSWindow *win = (NSWindow *)w;
	return (win.isVisible && !win.isMiniaturized) ? 1 : 0;
}

static NSHashTable *openWhenHidden;

static void watchHide(void) {
	if (openWhenHidden != nil) return;
	openWhenHidden = [[NSHashTable weakObjectsHashTable] retain];
	[[NSNotificationCenter defaultCenter] addObserverForName:NSApplicationWillHideNotification object:nil queue:nil usingBlock:^(NSNotification *n) {
		[openWhenHidden removeAllObjects];
		for (NSWindow *w in NSApp.windows) {
			if (w.isVisible) [openWhenHidden addObject:w];
		}
	}];
}

static int windowIsUp(void *w) {
	if (w == nil) return 0;
	NSWindow *win = (NSWindow *)w;
	return (win.isVisible || win.isMiniaturized || (NSApp.isHidden && [openWhenHidden containsObject:win])) ? 1 : 0;
}

static void setPanelLevel(void *w) {
	if (w == nil) return;
	((NSWindow *)w).level = NSStatusWindowLevel;
}

static int appRegular(void) { return [NSApp activationPolicy] == NSApplicationActivationPolicyRegular; }
static void setRegular(int on) {
	[NSApp setActivationPolicy:on ? NSApplicationActivationPolicyRegular : NSApplicationActivationPolicyAccessory];
}
static void activateApp(void) { [NSApp activateIgnoringOtherApps:YES]; }
static void activateAgain(void) {
	NSRunningApplication *dock = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.dock"].firstObject;
	if (dock != nil) [dock activateWithOptions:0];
	[NSApp activateIgnoringOtherApps:YES];
}

static NSStatusBarButton *findStatusButtonInView(NSView *view) {
	if (view == nil) return nil;
	if ([view isKindOfClass:[NSStatusBarButton class]]) {
		return (NSStatusBarButton *)view;
	}
	for (NSView *sub in view.subviews) {
		NSStatusBarButton *found = findStatusButtonInView(sub);
		if (found != nil) return found;
	}
	return nil;
}

static NSStatusBarButton *findVaneStatusButton(void) {
	for (NSWindow *win in [NSApp windows]) {
		NSStatusBarButton *btn = findStatusButtonInView(win.contentView);
		if (btn != nil) return btn;
		if (win.contentView != nil && win.contentView.superview != nil) {
			btn = findStatusButtonInView(win.contentView.superview);
			if (btn != nil) return btn;
		}
	}
	return nil;
}

static int setMacTrayComposite(int stateCode, const char *badge, int showRate, const char *upText, const char *downText) {
	NSStatusBarButton *btn = findVaneStatusButton();
	if (btn == nil) return 0;

	CGFloat heightPt = [[NSStatusBar systemStatusBar] thickness];
	if (heightPt < 20.0) heightPt = 22.0;

	NSString *badgeStr = (badge != NULL && badge[0] != '\0') ? [NSString stringWithUTF8String:badge] : @"";
	NSString *upStr = upText != NULL ? [NSString stringWithUTF8String:upText] : @"0 KB/s";
	NSString *dnStr = downText != NULL ? [NSString stringWithUTF8String:downText] : @"0 KB/s";

	NSMutableParagraphStyle *ps = [[[NSMutableParagraphStyle alloc] init] autorelease];
	ps.alignment = NSTextAlignmentRight;
	ps.lineBreakMode = NSLineBreakByClipping;
	NSFont *rateFont = [NSFont monospacedDigitSystemFontOfSize:9.5 weight:NSFontWeightMedium];
	NSDictionary *rAttrs = @{
		NSFontAttributeName: rateFont,
		NSForegroundColorAttributeName: [NSColor blackColor],
		NSParagraphStyleAttributeName: ps,
	};

	const CGFloat iconAreaW = 20.5;
	const CGFloat gap = 3.5;
	CGFloat rateColW = 0.0;
	NSSize upSize = NSZeroSize;
	NSSize dnSize = NSZeroSize;
	CGFloat widthPt = iconAreaW;
	if (showRate) {
		upSize = [upStr sizeWithAttributes:rAttrs];
		dnSize = [dnStr sizeWithAttributes:rAttrs];
		CGFloat maxTextW = fmax(upSize.width, dnSize.width);
		rateColW = fmax(42.0, ceil(maxTextW) + 1.0);
		widthPt = iconAreaW + gap + rateColW + 1.5;
	}

	NSImage *img = [NSImage imageWithSize:NSMakeSize(widthPt, heightPt) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
		NSGraphicsContext *nsCtx = [NSGraphicsContext currentContext];
		if (nsCtx == nil) return NO;
		CGContextRef cg = [nsCtx CGContext];

		// Crisp rendering on transparent menu bar surface (avoid LCD font smoothing blur).
		CGContextSetAllowsAntialiasing(cg, true);
		CGContextSetShouldAntialias(cg, true);
		CGContextSetAllowsFontSmoothing(cg, false);
		CGContextSetShouldSmoothFonts(cg, false);
		CGContextSetAllowsFontSubpixelPositioning(cg, true);
		CGContextSetShouldSubpixelPositionFonts(cg, true);

		CGFloat midY = heightPt / 2.0;

		// Isolate icon + badge masking in a transparency layer so Clear/DestinationOut never leak.
		CGContextBeginTransparencyLayer(cg, NULL);

		// 1. Compact vector capsule V glyph (compact status bar glyph).
		const CGFloat topY = midY + 5.0;
		const CGFloat botY = midY - 4.8;
		const CGFloat leftX = 4.2;
		const CGFloat rightX = 14.0;
		const CGFloat botX = 9.1;
		const CGFloat outerW = 3.6;
		const CGFloat innerW = 1.4;

		CGContextSetLineCap(cg, kCGLineCapRound);
		CGContextSetLineJoin(cg, kCGLineJoinRound);

		NSBezierPath *fullV = [NSBezierPath bezierPath];
		[fullV moveToPoint:NSMakePoint(leftX, topY)];
		[fullV lineToPoint:NSMakePoint(botX, botY)];
		[fullV lineToPoint:NSMakePoint(rightX, topY)];
		fullV.lineCapStyle = NSLineCapStyleRound;
		fullV.lineJoinStyle = NSLineJoinStyleRound;

		[[NSColor blackColor] setStroke];
		fullV.lineWidth = outerW;
		[fullV stroke];

		if (stateCode == 0 || stateCode == 1 || stateCode == 3) {
			// Hollow out the capsule interior for disconnected / connecting / error.
			CGContextSaveGState(cg);
			CGContextSetBlendMode(cg, kCGBlendModeClear);
			fullV.lineWidth = innerW;
			[fullV stroke];
			CGContextRestoreGState(cg);
		}
		if (stateCode == 1) {
			// Connecting: fill the left arm solid.
			NSBezierPath *leftArm = [NSBezierPath bezierPath];
			[leftArm moveToPoint:NSMakePoint(leftX, topY)];
			[leftArm lineToPoint:NSMakePoint(botX, botY)];
			leftArm.lineCapStyle = NSLineCapStyleRound;
			leftArm.lineWidth = outerW;
			[[NSColor blackColor] setStroke];
			[leftArm stroke];
		}
		if (stateCode == 3) {
			// Error: solid dot above the vertex.
			CGFloat r = 1.4;
			NSRect dotRect = NSMakeRect(botX - r, topY - 1.2 - r, r * 2.0, r * 2.0);
			[[NSColor blackColor] setFill];
			[[NSBezierPath bezierPathWithOvalInRect:dotRect] fill];
		}

		// 2. Compact bottom-right inverted mode badge ("E" / "R" / "G") with compact status bar scale.
		if (badgeStr.length > 0) {
			NSRect badgeRect = NSMakeRect(10.6, midY - 8.8, 8.6, 8.6);
			NSRect haloRect = NSInsetRect(badgeRect, -0.8, -0.8);

			CGContextSaveGState(cg);
			CGContextSetBlendMode(cg, kCGBlendModeClear);
			[[NSBezierPath bezierPathWithRoundedRect:haloRect xRadius:2.7 yRadius:2.7] fill];
			CGContextRestoreGState(cg);

			[[NSColor blackColor] setFill];
			[[NSBezierPath bezierPathWithRoundedRect:badgeRect xRadius:2.1 yRadius:2.1] fill];

			NSDictionary *bAttrs = @{
				NSFontAttributeName: [NSFont systemFontOfSize:6.8 weight:NSFontWeightBold],
				NSForegroundColorAttributeName: [NSColor blackColor],
			};
			NSSize ts = [badgeStr sizeWithAttributes:bAttrs];
			CGFloat bx = floor((badgeRect.origin.x + (badgeRect.size.width - ts.width) / 2.0) * 2.0) / 2.0;
			CGFloat by = floor((badgeRect.origin.y + (badgeRect.size.height - ts.height) / 2.0) * 2.0) / 2.0;
			CGContextSaveGState(cg);
			CGContextSetBlendMode(cg, kCGBlendModeDestinationOut);
			[badgeStr drawAtPoint:NSMakePoint(bx, by) withAttributes:bAttrs];
			CGContextRestoreGState(cg);
		}

		CGContextEndTransparencyLayer(cg);

		// 3. Tightly spaced, crisp dual-line monospaced live rates.
		if (showRate) {
			CGFloat textX = iconAreaW + gap;
			CGFloat lineH = ceil(fmax(upSize.height, dnSize.height));
			CGFloat upY = floor((midY - 0.5) * 2.0) / 2.0;
			CGFloat dnY = floor((midY - lineH + 1.5) * 2.0) / 2.0;
			if (dnY < 0.5) dnY = 0.5;
			if (upY + upSize.height > heightPt - 0.5) {
				upY = floor((heightPt - 0.5 - upSize.height) * 2.0) / 2.0;
			}
			[upStr drawInRect:NSMakeRect(textX, upY, rateColW, lineH) withAttributes:rAttrs];
			[dnStr drawInRect:NSMakeRect(textX, dnY, rateColW, lineH) withAttributes:rAttrs];
		}

		return YES;
	}];

	[img setTemplate:YES];
	btn.image = img;
	btn.imagePosition = NSImageOnly;
	return 1;
}

static void dockOnFullscreen(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		__block BOOL again = NO;
		[[NSNotificationCenter defaultCenter] addObserverForName:NSWindowWillEnterFullScreenNotification object:nil queue:nil usingBlock:^(NSNotification *n) {
			if ([NSApp activationPolicy] == NSApplicationActivationPolicyRegular) return;
			again = [NSApp isActive];
			[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		}];
		[[NSNotificationCenter defaultCenter] addObserverForName:NSWindowDidEnterFullScreenNotification object:nil queue:nil usingBlock:^(NSNotification *n) {
			if (!again) return;
			again = NO;
			activateAgain();
		}];
	});
}
*/
import "C"

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func mainMacWindow() application.MacWindow {
	return application.MacWindow{
		TitleBar: application.MacTitleBarHiddenInset,
		CollectionBehavior: application.MacWindowCollectionBehaviorMoveToActiveSpace |
			application.MacWindowCollectionBehaviorFullScreenPrimary,
	}
}

func plainTitlebar(w *application.WebviewWindow) {
	if w == nil {
		return
	}
	application.InvokeSync(func() {
		if p := w.NativeWindow(); p != nil {
			C.solidFrame(p)
			C.quietToolbar(p)
			C.insetLights(p)
		}
	})
}

func dockPolicy(on bool) application.ActivationPolicy {
	if on {
		return application.ActivationPolicyRegular
	}
	return application.ActivationPolicyAccessory
}

func setDock(on, front bool) {
	application.InvokeSync(func() {
		regular := C.appRegular() != 0
		if regular == on {
			if front {
				C.activateApp()
			}
			return
		}
		if on {
			C.setRegular(1)
			if front {
				C.activateAgain()
			}
		} else {
			C.setRegular(0)
			if front {
				C.activateApp()
			}
		}
	})
}

func dockOnFullscreen() { C.dockOnFullscreen() }

func setPageZoom(w *application.WebviewWindow, z float64) {
	if w == nil {
		return
	}
	if p := w.NativeWindow(); p != nil {
		C.setPageZoom(p, C.double(z))
	}
}

func glidePanel(w *application.WebviewWindow, width, height int) bool {
	if w == nil {
		return false
	}
	p := w.NativeWindow()
	if p == nil {
		return false
	}
	C.glidePanelHeight(p, C.int(width), C.int(height))
	return true
}

func windowOpen(w *application.WebviewWindow) bool {
	if w == nil {
		return false
	}
	p := w.NativeWindow()
	if p == nil {
		return false
	}
	return C.windowIsOpen(p) != 0
}

func watchHide() { C.watchHide() }

func windowUp(w *application.WebviewWindow) bool {
	if w == nil {
		return false
	}
	p := w.NativeWindow()
	if p == nil {
		return false
	}
	return C.windowIsUp(p) != 0
}

func activateApp() { C.activateApp() }

func lowerPanelLevel(w *application.WebviewWindow) {
	if w == nil {
		return
	}
	if p := w.NativeWindow(); p != nil {
		C.setPanelLevel(p)
	}
}

func setMacTrayStatus(state, badge string, showRate bool, upText, downText string) bool {
	stateCode := C.int(0)
	switch state {
	case "connecting":
		stateCode = 1
	case "connected":
		stateCode = 2
	case "error":
		stateCode = 3
	}
	cBadge := C.CString(badge)
	defer C.free(unsafe.Pointer(cBadge))
	cUp := C.CString(upText)
	defer C.free(unsafe.Pointer(cUp))
	cDown := C.CString(downText)
	defer C.free(unsafe.Pointer(cDown))
	sr := C.int(0)
	if showRate {
		sr = 1
	}
	return C.setMacTrayComposite(stateCode, cBadge, sr, cUp, cDown) != 0
}

func windowsAppOptions() application.WindowsOptions {
	return application.WindowsOptions{
		DisableQuitOnLastWindowClosed: true,
	}
}

func detachCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}

// appIconFor lets macOS use the bundle's compiled Assets.car / AppIcon.icns when bundled.
func appIconFor() []byte {
	if exe, err := os.Executable(); err == nil {
		resDir := filepath.Join(filepath.Dir(exe), "..", "Resources")
		if _, err := os.Stat(filepath.Join(resDir, "Assets.car")); err == nil {
			return nil
		}
		if _, err := os.Stat(filepath.Join(resDir, "AppIcon.icns")); err == nil {
			return nil
		}
	}
	return fallbackAppIconPNG()
}
