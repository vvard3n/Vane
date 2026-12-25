//go:build darwin && cgo && !nogui

package autostart

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework ServiceManagement
#include <stdlib.h>
#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>

static long vaneLegacyStatus(const char *path) {
	if (@available(macOS 13.0, *)) {
		NSAutoreleasePool *pool = [[NSAutoreleasePool alloc] init];
		NSURL *u = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
		long status = (long)[SMAppService statusForLegacyURL:u];
		[pool drain];
		return status;
	}
	return -1;
}
*/
import "C"

import "unsafe"

func init() {
	legacyStatus = func(path string) int {
		p := C.CString(path)
		defer C.free(unsafe.Pointer(p))
		return int(C.vaneLegacyStatus(p))
	}
}
