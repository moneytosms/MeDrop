package client

import (
	"context"
	"errors"
	"testing"
)

type checkedClipboardFixture func(context.Context) (string, bool)

func (f checkedClipboardFixture) AcceptText(ctx context.Context) (string, bool) { return f(ctx) }

func TestCheckedClipboardCopyPreflightAcceptanceWriteBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name          string
		want          CheckedClipboardCopyResult
		reads, writes int
	}{
		{"unavailable", CheckedCopyUnavailable, 0, 0},
		{"canceled-before", CheckedCopyCanceled, 0, 0},
		{"canceled-preflight", CheckedCopyCanceled, 0, 0},
		{"unconfirmed", CheckedCopyUnconfirmed, 1, 0},
		{"canceled-after", CheckedCopyWriteUnconfirmed, 1, 0},
		{"writer-failed", CheckedCopyWriteUnconfirmed, 1, 1},
		{"written", CheckedCopyWritten, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.name == "canceled-before" {
				cancel()
			}
			reads, writes, probes := 0, 0, 0
			const payload = "<b>literal</b>\x1b[2J"
			offer := checkedClipboardFixture(func(c context.Context) (string, bool) {
				reads++
				if probes != 1 {
					t.Fatal("accepted without preflight")
				}
				if _, ok := c.Deadline(); !ok {
					t.Fatal("acceptance is unbounded")
				}
				if tc.name == "canceled-after" {
					cancel()
				}
				return payload, tc.name != "unconfirmed"
			})
			preflight := func() (ClipboardTextWriter, error) {
				probes++
				if tc.name == "unavailable" {
					return nil, errors.New(payload)
				}
				if tc.name == "canceled-preflight" {
					cancel()
				}
				return func(c context.Context, text string) error {
					writes++
					if reads != 1 || text != payload {
						t.Fatal("writer got incorrect payload")
					}
					if _, ok := c.Deadline(); !ok {
						t.Fatal("write is unbounded")
					}
					if tc.name == "writer-failed" {
						return errors.New(payload)
					}
					return nil
				}, nil
			}
			result := CopyCheckedClipboard(ctx, offer, preflight)
			if result != tc.want || reads != tc.reads || writes != tc.writes {
				t.Fatalf("result=%s accept=%d writes=%d", result, reads, writes)
			}
			if tc.name == "canceled-before" && probes != 0 {
				t.Fatal("canceled review performed preflight")
			}
		})
	}
}
