package tui

import (
	"fmt"
	"math"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type queueProgress struct {
	Phase             string   `json:"phase"`
	TotalBytes        int64    `json:"total_bytes"`
	StreamedBytes     int64    `json:"streamed_bytes"`
	AcknowledgedBytes int64    `json:"acknowledged_bytes"`
	BytesPerSecond    *float64 `json:"bytes_per_second"`
	ETASeconds        *float64 `json:"eta_seconds"`
}

type queueTick struct{ id int }

func queueMode(mode string) bool { return mode == "queue" || mode == "queue actions" }

func nextQueueTick(id int) tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return queueTick{id} })
}

func progressLines(p *queueProgress) []string {
	if p == nil || p.TotalBytes < 0 || p.StreamedBytes < 0 || p.AcknowledgedBytes < 0 {
		return nil
	}
	switch p.Phase {
	case "preparing":
		return []string{"Preparing files…"}
	case "awaiting_receipt":
		return []string{"Waiting for peer receipt"}
	case "streaming":
		sent := min(p.StreamedBytes, p.TotalBytes)
		acked := min(p.AcknowledgedBytes, p.TotalBytes)
		lines := []string{fmt.Sprintf("Streamed: %d/%d B", sent, p.TotalBytes),
			fmt.Sprintf("Peer receipts: %d B", acked)}
		if p.BytesPerSecond != nil && *p.BytesPerSecond > 0 && !math.IsInf(*p.BytesPerSecond, 0) {
			rate := fmt.Sprintf("%.1f KiB/s", *p.BytesPerSecond/1024)
			if p.ETASeconds != nil && *p.ETASeconds > 0 && *p.ETASeconds < 86400 {
				rate += fmt.Sprintf("  ~%.0fs", math.Ceil(*p.ETASeconds))
			}
			lines = append(lines, rate)
		}
		return lines
	default:
		return nil
	}
}
