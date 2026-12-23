//go:build (android || metadata_native_sqlite) && cgo

package core

import (
	"net/url"

	_ "github.com/mattn/go-sqlite3"
)

// Android uses the NDK/Bionic-backed SQLite amalgamation because modernc's
// generated Linux libc issues legacy raw syscalls (including amd64 lstat)
// that Android legitimately rejects. The on-disk schema and file URI remain
// shared. The explicit host tag exercises this same driver in parity tests;
// cgo is required and there is deliberately no unsafe Android fallback.
const metadataDriver = "sqlite3"

func metadataDSN(path string) string {
	q := url.Values{
		"_busy_timeout": {"5000"},
		"_journal_mode": {"WAL"},
		"_synchronous":  {"FULL"},
		"_foreign_keys": {"ON"},
		"_txlock":       {"immediate"},
	}
	return metadataFileURI(path, q)
}
