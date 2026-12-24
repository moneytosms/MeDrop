//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
static bool applicationHidden(void) { return [NSApp isHidden]; }
*/
import "C"

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func init() {
	platformWindowHidden = func(ctx context.Context) bool {
		return runtime.WindowIsMinimised(ctx) || bool(C.applicationHidden())
	}
}
