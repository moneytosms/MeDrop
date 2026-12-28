package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.installMenuBar()
	a.startWallpaperLoop(ctx)
	a.migrateLegacyAutostart()
	a.refreshAutostart()
	a.startShareMenu()
	if a.fileOpens != nil {
		a.fileOpens.setReady(ctx)
	}
}

func (a *App) ClearClipboardHistory() (DesktopClipboardHistoryClear, error) {
	return a.clearClipboardHistory(a.ctx, func() (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Clear saved clipboard history?",
			Message: "Delete all saved clipboard history on this device? This does not change your current clipboard, offers, or history settings.",
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	})
}
func (a *App) RemoveClipboardHistoryEntry(key string) (DesktopClipboardHistoryRemoval, error) {
	return a.removeClipboardHistoryEntry(a.ctx, key, func() (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Remove saved clipboard entry?",
			Message: "Remove this one saved item from local clipboard history? Your current clipboard and other saved items stay unchanged.",
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	})
}

// StartPrivateDaemon requires a fresh native confirmation of the exact
// local endpoint and configured executable before opening any peer listener.
func (a *App) StartPrivateDaemon(address string) (bool, error) {
	return a.reviewStartPrivateDaemon(address, func(bind string) (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Start private sharing?",
			Message: fmt.Sprintf("Listen for MeDrop connections only on %s?\nExecutable: %s\nOnly paired devices may transfer. This engine may keep running when the window closes.", bind, strconv.QuoteToASCII(a.daemon)),
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	}, a.PrivateInterfaces, a.startDaemonAt)
}

func (a *App) ChooseFiles() ([]string, error) {
	return runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose files to share"})
}
func (a *App) ChooseFolder() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose a folder to share"})
}

// ShareOneToMany uses a new native picker and a native exact-recipient review.
func (a *App) ShareOneToMany(kind string, peers []FanoutPeer) (FanoutResult, error) {
	return a.queueReviewedFanout(a.ctx, kind, peers, func() (string, error) {
		if kind == "folder" {
			return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose one folder to share with selected devices"})
		}
		return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose one file to share with selected devices"})
	}, func(path string, recipients []FanoutPeer) (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Review exact multi-device share", Message: fanoutReviewMessage(path, recipients), Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No"})
		return answer == "Yes", err
	})
}
func (a *App) PasteClipboard() (string, error) { return runtime.ClipboardGetText(a.ctx) }
func (a *App) CopyText(text string) error      { return runtime.ClipboardSetText(a.ctx, text) }

func (a *App) confirmDraftClipboardPolicy(review draftPolicyReview) (bool, error) {
	answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type: runtime.QuestionDialog, Title: "Review automatic clipboard policy", Message: review.message(),
		Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
	})
	return answer == "Yes", err
}
func (a *App) EnableDraftClipboardPolicy(peer, pin string) (DraftPolicyReceipt, error) {
	return a.reviewDraftClipboardPolicy("enable-target", peer, pin, a.confirmDraftClipboardPolicy)
}
func (a *App) PauseDraftClipboardPolicy(peer, pin string) (DraftPolicyReceipt, error) {
	return a.reviewDraftClipboardPolicy("pause-target", peer, pin, a.confirmDraftClipboardPolicy)
}

// Native UI confirmation of the distinct application-inbox delivery mode.
func (a *App) StartDraftClipboardDelivery(peer, pin string) (string, error) {
	return a.startReviewedDraftDelivery(peer, pin, func() (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Start app-inbox delivery?", Message: fmt.Sprintf("Each selected copy from the Clipboard draft may deliver literal text to %s if that exact device has opted in.\nFingerprint: %s\nNo OS clipboard monitoring or automatic system clipboard writing. If delivery is not confirmed, a manual offer may remain available. Do not replay automatically.", strconv.QuoteToASCII(peer), pin), Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No"})
		return answer == "Yes", err
	})
}
func (a *App) confirmSourceInbox(review sourceInboxReview) (bool, error) {
	answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Review application inbox", Message: review.message(), Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No"})
	return answer == "Yes", err
}
func (a *App) EnableSourceInbox(peer, pin string) (SourceInboxReceipt, error) {
	return a.reviewSourceInbox("enable", peer, pin, "", a.confirmSourceInbox)
}
func (a *App) PauseSourceInbox(peer, pin string) (SourceInboxReceipt, error) {
	return a.reviewSourceInbox("pause", peer, pin, "", a.confirmSourceInbox)
}
func (a *App) ClearSourceInbox(peer, pin, generation string) (SourceInboxReceipt, error) {
	return a.reviewSourceInbox("clear", peer, pin, generation, a.confirmSourceInbox)
}
func (a *App) CopySourceInbox(peer, pin, generation, digest string) error {
	return a.copySourceInboxReviewed(peer, pin, generation, digest, a.CopyText)
}

// SaveReviewedClipboardPNG opens a native chooser for the already verified PNG staged in memory for export.
func (a *App) SaveReviewedClipboardPNG(key string) (bool, error) {
	return a.saveReviewedClipboardPNG(a.ctx, key, func() (string, error) {
		return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title: "Save verified clipboard PNG", DefaultFilename: "clipboard.png",
		})
	})
}

// SaveClipboardPNG chooses a local destination before pulling the one-time offer.
func (a *App) SaveClipboardPNG(peer, pin string) (ClipboardPNGSave, error) {
	return a.saveClipboardPNG(a.ctx, peer, pin, func() (string, error) {
		return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title: "Save one-time clipboard PNG", DefaultFilename: "clipboard.png",
		})
	})
}

// OfferClipboardPNG shares only a file chosen and confirmed in native dialogs.
func (a *App) OfferClipboardPNG(peer, pin string) (*ClipboardOfferReceipt, error) {
	return a.offerClipboardPNG(a.ctx, peer, pin, func() (string, error) {
		return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
			Title:   "Choose an existing PNG to offer",
			Filters: []runtime.FileFilter{{DisplayName: "PNG images", Pattern: "*.png"}},
		})
	}, func(path string, size int64) (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Offer this PNG once?",
			Message: fmt.Sprintf("Offer %s (%d bytes) to %s?\nDevice fingerprint: %s\nThe original bytes, including image metadata, will be shared. This replaces the previous offer.",
				strconv.QuoteToASCII(path), size, strconv.QuoteToASCII(peer), pin),
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	})
}

// SaveInbox opens a native destination chooser; an existing file is never replaced.
func (a *App) SaveInbox(path string) (bool, error) {
	item, err := a.exportRecord(path)
	if err != nil {
		return false, err
	}
	target, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: "Save received file as", DefaultFilename: filepath.Base(item.Path)})
	if err != nil || target == "" {
		return false, err
	}
	if err := a.exportInbox(item, target); err != nil {
		return false, err
	}
	return true, nil
}

// ApproveClipboardFileRequest accepts only an opaque notice identifier.
func (a *App) ApproveClipboardFileRequest(noticeID string) (DesktopClipboardFileApproval, error) {
	return a.approveClipboardFileRequest(a.ctx, noticeID, func() (string, error) {
		return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose the requested local file"})
	}, func(notice DesktopClipboardFileNotice) (bool, error) {
		result, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Queue this file for sending?",
			Message: fmt.Sprintf("Send %q (%d bytes) to %q? Only this file will be queued.", notice.FileRef.Name, notice.FileRef.Size, notice.Peer),
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return result == "Yes", err
	})
}

// ChoosePairingPNG reads only a local file selected through the native dialog.
// The WebView receives bounded pixels for the existing offline QR decoder.
func (a *App) ChoosePairingPNG() (*PairingImage, error) {
	return a.choosePairingImage(a.ctx, func() (string, error) {
		return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
			Title:   "Choose a pairing QR PNG",
			Filters: []runtime.FileFilter{{DisplayName: "PNG images", Pattern: "*.png"}},
		})
	})
}

// ReviewIncomingRequest accepts only an opaque exact ID and decision.
func (a *App) ReviewIncomingRequest(id, action string) (bool, error) {
	return a.decideDesktopIncoming(a.ctx, id, action, func(n desktopIncomingNotice) (bool, error) {
		title := "Approve incoming item?"
		if action == "decline" {
			title = "Decline incoming item?"
		}
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: title, Message: n.confirmation(action),
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	})
}

// DismissInboxItem hides only the reviewed record; file contents and the
// completed transfer receipt are not deleted.
func (a *App) DismissInboxItem(key, digest string) (bool, error) {
	return a.dismissInboxRecord(a.ctx, key, digest, func(item desktopDismissItem) (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Hide this inbox record?",
			Message: fmt.Sprintf("Hide %s (%d bytes) from %s?\nStored path: %s\nContent SHA-256: %s\nThe stored bytes and completed transfer receipt will remain. This does not delete the file.", strconv.QuoteToASCII(item.Name), item.Size, strconv.QuoteToASCII(item.Sender), strconv.QuoteToASCII(item.Path), item.Digest),
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	})
}

// Linux native camera is optional and never runs as a consequence of
// discovery, a file import or a failed WebView camera request.
func (a *App) NativePairingCameraAvailable() bool { return nativeQRAvailable() }
func (a *App) ReserveNativePairingCamera() (string, error) {
	if !nativeQRAvailable() {
		return "", fmt.Errorf("native camera unavailable")
	}
	return a.reserveNativeQR(a.ctx)
}
func (a *App) CancelNativePairingCamera(token string) { a.cancelNativeQR(token) }
func (a *App) ScanNativePairingCamera(token string) (string, error) {
	return a.runNativeQR(token, func() (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Open local QR camera?",
			Message: "Open the optional system QR scanner for up to one minute? It shows a local camera preview and reads the first QR code. Nothing is connected or trusted automatically.",
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	}, runNativeCamera)
}

// ReviewPeerIncomingPolicy changes neither peer trust nor other receiving settings.
func (a *App) ReviewPeerIncomingPolicy(peer, pin, revision, expected, mode string) (bool, error) {
	return a.reviewIncomingPolicy(a.ctx, peer, pin, revision, expected, mode, func(old, newValue bool) (bool, error) {
		warning := "Existing pending approvals may become invalid when policy changes."
		if !newValue {
			warning += " This device's queued, permitted items may proceed without review under the selected effective policy."
		}
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Change this device's incoming approval policy?",
			Message: fmt.Sprintf("Device: %s\nFull fingerprint: %s\nCurrent mode: %s (%s)\nNew mode: %s (%s)\n\n%s", strconv.QuoteToASCII(peer), pin, expected, policyModeText(old), mode, policyModeText(newValue), warning),
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	})
}

// ForwardInboxItem accepts only the exact saved record and selected trusted
// destination. Native approval neither changes trust nor reads any path.
func (a *App) ForwardInboxItem(key, digest, peer, pin string) (string, error) {
	return a.forwardInboxRecord(a.ctx, key, digest, peer, pin, func(item desktopDismissItem) (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Forward received item?",
			Message: fmt.Sprintf("Queue a verified copy of %s (%d bytes, %s) from %s to %s?\nSource SHA-256: %s\nDestination full fingerprint: %s\nThe original remains. A queued transfer is not a delivery confirmation.", strconv.QuoteToASCII(item.Name), item.Size, item.Kind, strconv.QuoteToASCII(item.Sender), strconv.QuoteToASCII(peer), item.Digest, pin),
			Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No",
		})
		return answer == "Yes", err
	})
}

// RestoreInboxReceipt changes the visibility of only an exact archived record.
func (a *App) RestoreInboxReceipt(key, digest string) (bool, error) {
	return a.restoreDesktopArchived(a.ctx, key, digest, func(item desktopArchivedReceipt) (bool, error) {
		answer, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Restore this inbox receipt?", Message: item.confirmation(), Buttons: []string{"No", "Yes"}, DefaultButton: "No", CancelButton: "No"})
		return answer == "Yes", err
	})
}
