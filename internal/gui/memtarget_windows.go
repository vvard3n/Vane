//go:build windows && !nogui

package gui

import (
	"fmt"
	"log"
	"reflect"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"
)

// lowWhileHidden puts w's WebView2 on the low memory usage target while it is
// hidden (ICoreWebView2_19::put_MemoryUsageTargetLevel), and restores normal
// when shown. The page remains loaded and running until lightweight mode
// releases the webview.
func lowWhileHidden(w *application.WebviewWindow) {
	set := func(low bool) {
		application.InvokeAsync(func() {
			if low && w.IsVisible() {
				return
			}
			if err := memoryTarget(w, low); err != nil {
				log.Printf("webview memory target (%s window): %v", w.Name(), err)
			}
		})
	}
	w.OnWindowEvent(events.Windows.WindowHide, func(*application.WindowEvent) { set(true) })
	w.OnWindowEvent(events.Windows.WindowShow, func(*application.WindowEvent) { set(false) })
	w.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) { set(true) })
}

const (
	memoryTargetNormal = 0
	memoryTargetLow    = 1
)

var iidCoreWebView2_19 = windows.GUID{
	Data1: 0x6921f954,
	Data2: 0x79b0,
	Data3: 0x437f,
	Data4: [8]byte{0xa9, 0x97, 0xc8, 0x58, 0x11, 0x89, 0x7c, 0x68},
}

func memoryTarget(w *application.WebviewWindow, low bool) error {
	wv := chromiumPart(w, "webview")
	if wv == nil {
		return nil
	}
	// ICoreWebView2_19Vtbl: IUnknown(0..2), ..., put_MemoryUsageTargetLevel(120).
	const queryInterface, release, putLevel = 0, 2, 120
	var wv19 unsafe.Pointer
	if hr, _, _ := syscall.SyscallN(comMethod(wv, queryInterface), uintptr(wv),
		uintptr(unsafe.Pointer(&iidCoreWebView2_19)), uintptr(unsafe.Pointer(&wv19))); int32(hr) < 0 || wv19 == nil {
		return fmt.Errorf("ICoreWebView2_19: %w", windows.Errno(hr))
	}
	defer syscall.SyscallN(comMethod(wv19, release), uintptr(wv19))
	level := uintptr(memoryTargetNormal)
	if low {
		level = memoryTargetLow
	}
	if hr, _, _ := syscall.SyscallN(comMethod(wv19, putLevel), uintptr(wv19), level); int32(hr) < 0 {
		return fmt.Errorf("put_MemoryUsageTargetLevel(%d): %w", level, windows.Errno(hr))
	}
	return nil
}

func comMethod(p unsafe.Pointer, slot uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(p)
	return *(*uintptr)(unsafe.Add(vtbl, slot*unsafe.Sizeof(uintptr(0))))
}

// chromiumPart extracts an unexported COM pointer from Wails' windowsWebviewWindow.impl.chromium.
func chromiumPart(w *application.WebviewWindow, part string) unsafe.Pointer {
	if w == nil {
		return nil
	}
	v := reflect.ValueOf(w).Elem()
	for _, name := range []string{"impl", "chromium", part} {
		if v.Kind() != reflect.Struct {
			return nil
		}
		v = v.FieldByName(name)
		for v.IsValid() && v.Kind() == reflect.Interface {
			if v.IsNil() {
				return nil
			}
			v = v.Elem()
		}
		if !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() {
			return nil
		}
		if name != part {
			v = v.Elem()
		}
	}
	return v.UnsafePointer()
}
