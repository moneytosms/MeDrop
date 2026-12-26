//go:build windows

package main

import (
	"errors"
	"runtime"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procSequence     = user32.NewProc("GetClipboardSequenceNumber")
	procOpen         = user32.NewProc("OpenClipboard")
	procClose        = user32.NewProc("CloseClipboard")
	procEmpty        = user32.NewProc("EmptyClipboard")
	procGet          = user32.NewProc("GetClipboardData")
	procSet          = user32.NewProc("SetClipboardData")
	procAvailable    = user32.NewProc("IsClipboardFormatAvailable")
	procCount        = user32.NewProc("CountClipboardFormats")
	procRegister     = user32.NewProc("RegisterClipboardFormatW")
	procInputDesktop = user32.NewProc("OpenInputDesktop")
	procCloseDesktop = user32.NewProc("CloseDesktop")
	procAlloc        = kernel32.NewProc("GlobalAlloc")
	procFree         = kernel32.NewProc("GlobalFree")
	procLock         = kernel32.NewProc("GlobalLock")
	procUnlock       = kernel32.NewProc("GlobalUnlock")
	procSize         = kernel32.NewProc("GlobalSize")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDrop       = 15
)

type windowsClipboard struct{}

func newSystemClipboard() (systemClipboard, error) { return windowsClipboard{}, nil }

func registeredFormat(name string) uintptr {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	f, _, _ := procRegister.Call(uintptr(unsafe.Pointer(p)))
	return f
}

func available(format uintptr) bool {
	ok, _, _ := procAvailable.Call(format)
	return format != 0 && ok != 0
}

// withClipboard holds the clipboard, which another program may have open.
func withClipboard(use func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for range 20 {
		if ok, _, _ := procOpen.Call(0); ok != 0 {
			defer procClose.Call()
			use()
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("another program is holding the clipboard")
}

// clipboardBytes copies one format out, or nil if it is missing or larger than
// limit.
func clipboardBytes(format uintptr, limit int) []byte {
	handle, _, _ := procGet.Call(format)
	if handle == 0 {
		return nil
	}
	size, _, _ := procSize.Call(handle)
	if size == 0 || size > uintptr(limit) {
		return nil
	}
	address, _, _ := procLock.Call(handle)
	if address == 0 {
		return nil
	}
	defer procUnlock.Call(handle)
	// The address is memory Windows holds still until it is unlocked.
	return append([]byte(nil), unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&address))), int(size))...)
}

func (windowsClipboard) changes() uint64 {
	n, _, _ := procSequence.Call()
	return uint64(n)
}

func (windowsClipboard) read() clipCopy {
	out := clipOther
	err := withClipboard(func() {
		if n, _, _ := procCount.Call(); n == 0 {
			out = clipCopy{}
			return
		}
		// Password managers and others ask not to be watched or uploaded.
		if available(registeredFormat("ExcludeClipboardContentFromMonitorProcessing")) || available(registeredFormat("Clipboard Viewer Ignore")) || available(cfHDrop) {
			return
		}
		for _, name := range []string{"CanIncludeInClipboardHistory", "CanUploadToCloudClipboard"} {
			if f := registeredFormat(name); available(f) {
				if v := clipboardBytes(f, 64); len(v) < 4 || v[0]|v[1]|v[2]|v[3] == 0 {
					return
				}
			}
		}
		png := registeredFormat("PNG")
		switch {
		case available(cfUnicodeText):
			raw := clipboardBytes(cfUnicodeText, 2*sharedTextLimit+64)
			units := make([]uint16, 0, len(raw)/2)
			for i := 0; i+1 < len(raw); i += 2 {
				u := uint16(raw[i]) | uint16(raw[i+1])<<8
				if u == 0 {
					break
				}
				units = append(units, u)
			}
			if text := string(utf16.Decode(units)); text != "" && len(text) <= sharedTextLimit {
				out = clipCopy{kind: "text", data: []byte(text)}
			}
		case available(png):
			if raw := clipboardBytes(png, sharedPictureLimit); raw != nil {
				out = clipCopy{kind: "picture", data: raw}
			}
		case available(cfDIB):
			if raw := clipboardBytes(cfDIB, 4*dibMaxPixels+1024); raw != nil {
				if converted, err := dibToPNG(raw); err == nil && len(converted) <= sharedPictureLimit {
					out = clipCopy{kind: "picture", data: converted}
				}
			}
		}
	})
	if err != nil {
		return clipOther
	}
	return out
}

func setClipboard(format uintptr, data []byte) error {
	const movable = 0x0002
	handle, _, _ := procAlloc.Call(movable, uintptr(len(data)))
	if handle == 0 {
		return errors.New("out of memory")
	}
	address, _, _ := procLock.Call(handle)
	if address == 0 {
		procFree.Call(handle)
		return errors.New("out of memory")
	}
	copy(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&address))), len(data)), data)
	procUnlock.Call(handle)
	// Windows owns the memory once it has taken it.
	if ok, _, _ := procSet.Call(format, handle); ok == 0 {
		procFree.Call(handle)
		return errors.New("the clipboard did not take it")
	}
	return nil
}

func (windowsClipboard) write(c clipCopy) error {
	formats := map[uintptr][]byte{}
	if c.kind == "picture" {
		formats[registeredFormat("PNG")] = c.data
		if dib, err := pngToDIB(c.data); err == nil {
			formats[cfDIB] = dib
		}
	} else {
		units := utf16.Encode([]rune(string(c.data) + "\x00"))
		raw := make([]byte, 0, 2*len(units))
		for _, u := range units {
			raw = append(raw, byte(u), byte(u>>8))
		}
		formats[cfUnicodeText] = raw
	}
	var result error
	if err := withClipboard(func() {
		procEmpty.Call()
		for format, data := range formats {
			result = errors.Join(result, setClipboard(format, data))
		}
	}); err != nil {
		return err
	}
	return result
}

// A locked screen shows another desktop, which programs cannot open.
func (windowsClipboard) locked() bool {
	const switchDesktop = 0x0100
	desktop, _, _ := procInputDesktop.Call(0, 0, switchDesktop)
	if desktop == 0 {
		return true
	}
	procCloseDesktop.Call(desktop)
	return false
}

func (windowsClipboard) close() {}
