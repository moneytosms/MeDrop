package guest

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
)

var (
	//go:embed web/page.html
	pageHTML []byte
	//go:embed web/page.css
	pageCSS []byte
	//go:embed web/page.js
	pageJS []byte
	//go:embed web/vendor/noble-gcm.js
	nobleJS []byte
)

// The page is one file with nothing loaded from outside. The policy names
// exactly its own style and scripts.
var page, pagePolicy = func() ([]byte, string) {
	hash := func(b []byte) string {
		sum := sha256.Sum256(b)
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	out := pageHTML
	for mark, content := range map[string][]byte{"/*css*/": pageCSS, "/*noble*/": nobleJS, "/*js*/": pageJS} {
		out = bytes.Replace(out, []byte(mark), content, 1)
	}
	return out, "default-src 'none'; script-src " + hash(nobleJS) + " " + hash(pageJS) +
		"; style-src " + hash(pageCSS) + "; img-src data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}()
