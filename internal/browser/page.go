package browser

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/http"
)

const shareCSS = `
:root{color-scheme:light dark;font:16px/1.5 system-ui,sans-serif;--ink:#152846;--sub:#405775;--bg:#edf5ff;--card:#fff;--blue:#125ad3;--line:#c9dcf5}
*{box-sizing:border-box}
body{margin:0;min-height:100svh;display:grid;place-items:center;padding:1rem;background:var(--bg);color:var(--ink)}
main{width:min(100%,32rem);padding:clamp(1.25rem,5vw,2.5rem);background:var(--card);border:1px solid var(--line);border-radius:1.5rem}
.badge{display:grid;place-items:center;width:5rem;height:5rem;margin-bottom:1.5rem;border:1px solid var(--line);border-radius:50%;color:var(--blue)}
.badge svg{width:3.5rem;height:3.5rem}
.brand{font-size:.75rem;font-weight:750;letter-spacing:.12em;text-transform:uppercase;color:var(--sub)}
h1{font-size:clamp(1.7rem,6vw,2.35rem);line-height:1.12;margin:.35rem 0 .65rem}
p{color:var(--sub);margin:.4rem 0 1.25rem}
label{display:block;font-weight:650;margin-bottom:.45rem}
input{width:100%;font:inherit;padding:.7rem;border:1px solid var(--line);border-radius:.7rem;color:inherit;background:var(--bg)}
input::file-selector-button{font:inherit;padding:.25rem .6rem;margin-right:.6rem;cursor:pointer}
.action{display:block;width:100%;margin-top:1rem;min-height:3rem;padding:.75rem 1rem;border:0;border-radius:.75rem;text-align:center;text-decoration:none;color:white;background:#125ad3;font:inherit;font-weight:700;cursor:pointer}
:focus-visible{outline:3px solid var(--blue);outline-offset:3px}
.file{overflow-wrap:anywhere;border:1px solid var(--line);border-radius:.75rem;padding:.85rem}
.note{margin:1rem 0 0;font-size:.875rem}
@media(prefers-color-scheme:dark){:root{--ink:#e6efff;--sub:#b4c7e6;--bg:#101a2a;--card:#18263b;--blue:#89b9ff;--line:#3b5276}}
`

var sharePage = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Upload}}Send{{else}}Receive{{end}} a file · Device Share</title>
<style>` + shareCSS + `</style>
<main>
 <div class="badge" aria-hidden="true"><svg viewBox="0 0 64 64" fill="none" stroke="currentColor" stroke-width="2"><circle cx="32" cy="32" r="28" opacity=".25"/><circle cx="32" cy="32" r="20" opacity=".5"/><circle cx="32" cy="32" r="11"/><circle cx="32" cy="32" r="3" fill="currentColor" stroke="none"/></svg></div>
 <div class="brand">Device Share</div>
 {{if .Upload}}
 <h1>Send a file</h1><p>Choose one file up to 64 MiB to send to the device that shared this link.</p>
 <form method="post" enctype="multipart/form-data"><label for="file">File to send</label><input id="file" name="file" type="file" required><button class="action">Send file</button></form>
 <p class="note">This temporary link accepts one file.</p>
 {{else if .Exhausted}}
 <h1>Download unavailable</h1><p>This link has no download attempts left. Ask the sender for a new link.</p>
 {{else}}
 <h1>Receive a file</h1><p>A device has shared this file with you.</p>
 <div class="file"><strong>{{.Name}}</strong><br>{{.Size}} bytes</div>
 <a class="action" href="?download=1">Download file</a>
 {{if .Remaining}}<p class="note">Download attempts left: {{.Remaining}}. Starting a download uses one attempt, even if it is interrupted.</p>{{end}}
 <p class="note">Only open files you trust.</p>
 {{end}}
</main></html>`))

func pageHeaders(w http.ResponseWriter) {
	digest := sha256.Sum256([]byte(shareCSS))
	w.Header().Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; style-src 'sha256-%s'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'", base64.StdEncoding.EncodeToString(digest[:])))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

type pageData struct {
	Upload, Exhausted bool
	Name              string
	Size              int64
	Remaining         uint64
}

func renderPage(w http.ResponseWriter, upload bool, name string, size int64) {
	pageHeaders(w)
	_ = sharePage.Execute(w, pageData{Upload: upload, Name: name, Size: size})
}

func renderLimitedPage(w http.ResponseWriter, r *http.Request, name string, size int64, remaining uint64) {
	w.Header().Del("Content-Disposition")
	pageHeaders(w)
	if remaining == 0 {
		w.WriteHeader(http.StatusGone)
	}
	if r.Method != http.MethodHead {
		_ = sharePage.Execute(w, pageData{Exhausted: remaining == 0, Name: name, Size: size, Remaining: remaining})
	}
}
