package client

import (
	"context"
	"time"
)

// ReviewedClipboardText accepts only the already checked one-attempt handle.
type ReviewedClipboardText interface {
	AcceptText(context.Context) (string, bool)
}

type CheckedClipboardCopyResult string

const (
	CheckedCopyUnavailable      CheckedClipboardCopyResult = "unavailable"
	CheckedCopyCanceled         CheckedClipboardCopyResult = "canceled-before-accept"
	CheckedCopyUnconfirmed      CheckedClipboardCopyResult = "acceptance-unconfirmed"
	CheckedCopyWriteUnconfirmed CheckedClipboardCopyResult = "write-unconfirmed"
	CheckedCopyWritten          CheckedClipboardCopyResult = "written"
)

// CopyCheckedClipboard is called only after explicit reviewed confirmation.
// Preflight must not access clipboard content. No returned result contains
// payload bytes, generation tokens or raw daemon/writer errors.
func CopyCheckedClipboard(ctx context.Context, offer ReviewedClipboardText, preflight func() (ClipboardTextWriter, error)) CheckedClipboardCopyResult {
	if ctx.Err() != nil {
		return CheckedCopyCanceled
	}
	if offer == nil || preflight == nil {
		return CheckedCopyUnavailable
	}
	write, err := preflight()
	if err != nil || write == nil {
		return CheckedCopyUnavailable
	}
	if ctx.Err() != nil {
		return CheckedCopyCanceled
	}
	receive, stop := context.WithTimeout(ctx, 8*time.Second)
	text, ok := offer.AcceptText(receive)
	stop()
	if !ok {
		return CheckedCopyUnconfirmed
	}
	if ctx.Err() != nil {
		return CheckedCopyWriteUnconfirmed
	}
	output, end := context.WithTimeout(ctx, 3*time.Second)
	defer end()
	if output.Err() != nil || write(output, text) != nil || output.Err() != nil {
		return CheckedCopyWriteUnconfirmed
	}
	return CheckedCopyWritten
}
