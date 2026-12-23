//go:build !android && !metadata_native_sqlite

package core

import _ "modernc.org/sqlite"

const metadataDriver = "sqlite"

func metadataDSN(path string) string {
	return portableMetadataDSN(path)
}
