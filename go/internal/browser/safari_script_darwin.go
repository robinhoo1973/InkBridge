//go:build darwin && cgo

package browser

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#include <stdlib.h>

static char *inkCopy(NSString *s) {
	if (s == NULL) {
		return strdup("");
	}
	return strdup([s UTF8String]);
}

// inkRunAppleScript executes in the InkBridge process so macOS attributes the
// Automation prompt to InkBridge (and honors NSAppleEventsUsageDescription)
// instead of to the osascript helper.
static char *inkRunAppleScript(const char *source, char **errorOut) {
	@autoreleasepool {
		if (errorOut != NULL) {
			*errorOut = NULL;
		}
		NSString *text = [NSString stringWithUTF8String:source];
		if (text == nil) {
			if (errorOut != NULL) {
				*errorOut = strdup("invalid AppleScript source");
			}
			return NULL;
		}
		NSAppleScript *script = [[NSAppleScript alloc] initWithSource:text];
		NSDictionary *error = nil;
		NSAppleEventDescriptor *result = [script executeAndReturnError:&error];
		if (result == nil) {
			NSString *message = error != nil ? [error description] : @"AppleScript failed";
			if (errorOut != NULL) {
				*errorOut = inkCopy(message);
			}
			return NULL;
		}
		return inkCopy([result stringValue]);
	}
}

static void inkFreeCString(char *p) {
	free(p);
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func runSafariAppleScript(source string) (string, error) {
	csrc := C.CString(source)
	defer C.free(unsafe.Pointer(csrc))
	var cerr *C.char
	out := C.inkRunAppleScript(csrc, &cerr)
	if out == nil {
		msg := "AppleScript failed"
		if cerr != nil {
			msg = C.GoString(cerr)
			C.inkFreeCString(cerr)
		}
		return "", fmt.Errorf("%s", msg)
	}
	defer C.inkFreeCString(out)
	return C.GoString(out), nil
}
