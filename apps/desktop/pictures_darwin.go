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
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"
)

var qlmanagePath = "/usr/bin/qlmanage"

func init() {
	platformWallpaperPath = darwinWallpaperPath
	convertImageToJPEG = darwinConvertToJPEG
	platformVideoThumbnail = darwinVideoThumbnail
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

func darwinVideoThumbnail(ctx context.Context, src, ext string, expected os.FileInfo) ([]byte, error) {
	if ext == "" || videoThumbnailExt("x"+ext) != ext {
		return nil, errors.New("unsupported video type")
	}
	tmpDir, err := os.MkdirTemp("", "medrop-thumb-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	outDir := filepath.Join(tmpDir, "out")
	if err := os.Mkdir(outDir, 0700); err != nil {
		return nil, err
	}
	// Pass a fixed safe name inside our private temp dir so an untrusted
	// video filename can never become a flag, oversized path, or output name.
	inPath := filepath.Join(tmpDir, "input"+ext)
	if err := os.Link(src, inPath); err != nil {
		if err := os.Symlink(src, inPath); err != nil {
			return nil, err
		}
		if linked, err := os.Stat(inPath); err != nil || !linked.Mode().IsRegular() || !os.SameFile(expected, linked) {
			return nil, errors.New("video file changed")
		}
	} else if linked, err := os.Lstat(inPath); err != nil || !linked.Mode().IsRegular() || !os.SameFile(expected, linked) {
		return nil, errors.New("video file changed")
	}
	cmd := exec.CommandContext(ctx, qlmanagePath, "-t", "-s", strconv.Itoa(thumbnailMaxSide), "-o", outDir, inPath)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return readGeneratedThumbnailPNG(outDir, "input"+ext+".png")
}

func readGeneratedThumbnailPNG(outDir, preferred string) ([]byte, error) {
	readFile := func(name string) ([]byte, error) {
		p := filepath.Join(outDir, name)
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPictureReplyBytes {
			return nil, errors.New("invalid thumbnail output")
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxPictureReplyBytes+1))
		if err != nil || len(data) == 0 || len(data) > maxPictureReplyBytes {
			return nil, errors.New("invalid thumbnail output")
		}
		return data, nil
	}
	if data, err := readFile(preferred); err == nil {
		return data, nil
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return nil, err
	}
	var found string
	for _, e := range entries {
		if strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			if found != "" {
				return nil, errors.New("ambiguous thumbnail output")
			}
			found = e.Name()
		}
	}
	if found == "" {
		return nil, errors.New("no thumbnail generated")
	}
	return readFile(found)
}
