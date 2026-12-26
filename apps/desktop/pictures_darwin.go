//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

static char *copyMainScreenWallpaperPath(void) {
	__block char *result = NULL;
	void (^lookup)(void) = ^{
		@autoreleasepool {
			NSScreen *screen = [NSScreen mainScreen];
			if (screen == nil) {
				NSArray<NSScreen *> *screens = [NSScreen screens];
				if (screens.count > 0) screen = screens[0];
			}
			if (screen == nil) return;
			NSURL *url = [[NSWorkspace sharedWorkspace] desktopImageURLForScreen:screen];
			if (url == nil || ![url isFileURL]) return;
			NSString *path = [url path];
			if (path == nil || path.length == 0) return;
			const char *utf8 = [path UTF8String];
			if (utf8 != NULL) result = strdup(utf8);
		}
	};
	if ([NSThread isMainThread]) {
		lookup();
	} else {
		dispatch_sync(dispatch_get_main_queue(), lookup);
	}
	return result;
}
*/
import "C"

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"unsafe"
)

func init() {
	platformWallpaperPath = darwinWallpaperPath
	convertImageToJPEG = darwinConvertToJPEG
}

func darwinWallpaperPath() string {
	cpath := C.copyMainScreenWallpaperPath()
	if cpath == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cpath))
	return C.GoString(cpath)
}

func darwinConvertToJPEG(src string) ([]byte, error) {
	tmpDir, err := os.MkdirTemp("", "medrop-wp-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	dst := filepath.Join(tmpDir, "wallpaper.jpg")
	cmd := exec.Command("/usr/bin/sips", "-s", "format", "jpeg", "-s", "formatOptions", "82", "-Z", "1280", src, "--out", dst)
	if err := cmd.Run(); err != nil {
		return nil, errors.New("could not read that picture")
	}
	return os.ReadFile(dst)
}
