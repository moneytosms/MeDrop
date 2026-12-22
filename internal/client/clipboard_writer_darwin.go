package client

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Apple session properties are read-only metadata. The probe does not access
// NSPasteboard. The writer uses an explicit plain-string type (not pbcopy's
// content sniffing) and receives the payload exclusively through stdin.
// https://developer.apple.com/documentation/coregraphics/window-server-session-properties
// https://developer.apple.com/documentation/appkit/nspasteboard/setstring(_:fortype:)
const macClipboardSessionScript = `ObjC.import('Foundation');
ObjC.import('CoreGraphics');
function allowed() {
  var s=$.CGSessionCopyCurrentDictionary();
  if (!s) return false;
  var on=ObjC.unwrap(s.objectForKey($.kCGSessionOnConsoleKey));
  var login=ObjC.unwrap(s.objectForKey($.kCGSessionLoginDoneKey));
  return (on===true||on===1)&&(login===true||login===1);
}
`
const macClipboardProbe = macClipboardSessionScript + `ObjC.import('AppKit');
function run() { if(!allowed()||!$.NSPasteboard) throw Error('No local GUI session'); return 'ready'; }`
const macClipboardWrite = macClipboardSessionScript + `ObjC.import('AppKit');
function run() {
 if(!allowed()) throw Error('No local GUI session');
 var data=$.NSFileHandle.fileHandleWithStandardInput.readDataToEndOfFile;
 var text=$.NSString.alloc.initWithDataEncoding(data,$.NSUTF8StringEncoding);
 if(!text||!allowed()) throw Error('Invalid text or inactive session');
 var board=$.NSPasteboard.generalPasteboard;
 var type=$('public.utf8-plain-text');
 if(!board||!type) throw Error('Clipboard unavailable');
 board.clearContents;
 if(!board.setStringForType(text,type)) throw Error('Clipboard write unconfirmed');
 return 'written';
}`

func macClipboardConsoleUser() bool {
	st, err := os.Stat("/dev/console")
	if err != nil {
		return false
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	return ok && os.Getuid() != 0 && uint32(os.Getuid()) == owner.Uid
}
func preflightNativeClipboardWriter() (ClipboardTextWriter, error) {
	if !macClipboardConsoleUser() {
		return nil, errors.New("macOS clipboard requires the logged-in console user")
	}
	const exe = "/usr/bin/osascript"
	st, e := os.Stat(exe)
	if e != nil || !st.Mode().IsRegular() {
		return nil, errors.New("macOS clipboard writer unavailable")
	}
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	probe := exec.CommandContext(c, exe, "-l", "JavaScript", "-e", macClipboardProbe)
	probe.WaitDelay = time.Second
	out, e := probe.Output()
	if e != nil || strings.TrimSpace(string(out)) != "ready" {
		return nil, errors.New("macOS clipboard requires an active local graphical session")
	}
	return func(ctx context.Context, text string) error {
		if !macClipboardConsoleUser() {
			return errors.New("macOS console session changed")
		}
		if e := validateClipboardWriterText(text); e != nil {
			return e
		}
		cmd := exec.CommandContext(ctx, exe, "-l", "JavaScript", "-e", macClipboardWrite)
		cmd.Stdin = strings.NewReader(text)
		cmd.WaitDelay = time.Second
		out, e := cmd.Output()
		if e != nil || strings.TrimSpace(string(out)) != "written" {
			return errors.New("macOS clipboard write unconfirmed")
		}
		return nil
	}, nil
}
