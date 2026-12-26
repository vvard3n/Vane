//go:build darwin && cgo && !nogui

package gui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#include <stdlib.h>
#include <string.h>
#import <Foundation/Foundation.h>

static char *vanePreferredLocale(void) {
	@autoreleasepool {
		NSArray<NSString *> *langs = [NSLocale preferredLanguages];
		if (langs.count == 0) return NULL;
		const char *s = [langs.firstObject UTF8String];
		if (s == NULL) return NULL;
		return strdup(s);
	}
}
*/
import "C"

import "unsafe"

func detectSystemLocale() string {
	p := C.vanePreferredLocale()
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}
