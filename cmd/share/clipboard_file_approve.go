package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"time"

	"deviceshare/internal/client"
)

const clipboardApproveUsage = "usage: clip requests send NOTICE_ID LOCAL_FILE (interactive; requires an explicit confirmation)"

func clipApproveFileRequest(ctx context.Context, state string, machine, interactive bool, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 2 || machine || !interactive {
		return errors.New(clipboardApproveUsage)
	}
	notices, err := client.ClipboardRequestNotices(ctx, state)
	if err != nil {
		return err
	}
	var notice *client.ClipboardRequestNotice
	for i := range notices {
		if notices[i].ID == args[0] {
			notice = &notices[i]
			break
		}
	}
	if notice == nil || !time.Now().Before(notice.Expires) {
		return errors.New("file request is no longer available")
	}
	path, err := filepath.Abs(args[1])
	if err != nil {
		return errors.New("choose a matching local file")
	}
	info, err := client.PrepareClipboardRequestFile(ctx, *notice, path)
	if err != nil {
		return errors.New("choose a matching regular file no larger than 512 MiB")
	}
	if _, err = fmt.Fprintf(out, "Send %s (%d bytes) to %s?\nSHA256: %s\n[y/N] ", strconv.QuoteToASCII(path), info.Size(), strconv.QuoteToASCII(notice.Peer), info.Digest()); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(in, 16)).ReadString('\n')
	if err != nil || line != "y\n" && line != "y\r\n" {
		_, err = fmt.Fprintln(out, "No transfer queued.")
		return err
	}
	id, err := client.ApproveClipboardRequestFile(ctx, state, *notice, path, info)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Queued transfer %s. Not yet delivered or saved.\n", id)
	return err
}
