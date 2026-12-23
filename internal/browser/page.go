package browser

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html/template"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const shareCSS = `
:root{color-scheme:light dark;font:16px/1.5 system-ui,-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;--ink:#192332;--sub:#546277;--bg:#f1f3f6;--card:#fff;--blue:#205bc5;--action:#205bc5;--line:#dce2ea;--soft:#f6f8fb;--ring:#e9f1ff;--shadow:0 16px 52px #182c4010}
*{box-sizing:border-box}
body{margin:0;min-height:100svh;display:grid;place-items:center;padding:clamp(.75rem,3vw,2rem);background:var(--bg);color:var(--ink)}
main{width:min(100%,32rem);min-width:0;padding:clamp(1.25rem,5vw,2.4rem);background:var(--card);border:1px solid var(--line);border-radius:1.5rem;box-shadow:var(--shadow)}
.masthead{display:flex;justify-content:space-between;align-items:center;gap:.75rem;border-bottom:1px solid var(--line);padding-bottom:1rem;margin-bottom:1.75rem;flex-wrap:wrap}
.brand{font-size:.875rem;font-weight:680;letter-spacing:-.02em;color:var(--ink)}
.capability{font-size:.75rem;font-weight:550;background:var(--soft);color:var(--sub);border:1px solid var(--line);border-radius:2rem;padding:.3rem .65rem}
.badge{display:grid;place-items:center;width:5rem;height:5rem;margin:0 auto 1rem;border:1px solid var(--line);background:var(--ring);border-radius:50%;color:var(--blue)}
.badge svg{width:3.5rem;height:3.5rem}
h1{font-size:clamp(1.65rem,6vw,2.25rem);font-weight:670;letter-spacing:-.045em;line-height:1.12;margin:.35rem 0 .65rem;text-align:center;overflow-wrap:anywhere}
p{color:var(--sub);margin:.4rem 0 1.25rem;overflow-wrap:anywhere}
h1+p{text-align:center;margin-bottom:1.65rem}
label{display:block;font-size:.875rem;font-weight:650;margin-bottom:.55rem}
input{width:100%;min-width:0;font:inherit;padding:.8rem;border:1px dashed var(--line);border-radius:.9rem;color:inherit;background:var(--soft);min-height:3.75rem}
input::file-selector-button{font:inherit;font-weight:600;padding:.35rem .65rem;margin-right:.55rem;cursor:pointer;border:1px solid var(--line);color:var(--ink);background:var(--card);border-radius:.5rem}
.action:disabled{cursor:default;opacity:.75}
.action{display:block;width:100%;margin-top:.9rem;min-height:3rem;padding:.75rem 1rem;border:1px solid transparent;border-radius:.75rem;text-align:center;text-decoration:none;color:white;background:var(--action);font:inherit;font-weight:650;cursor:pointer;overflow-wrap:anywhere}
.action:not(:disabled):hover{filter:brightness(.94)}
:focus-visible{outline:3px solid var(--blue);outline-offset:3px}
.file{overflow-wrap:anywhere;border:1px solid var(--line);border-radius:.85rem;padding:1rem;background:var(--soft);min-width:0}
.file-summary{display:flex;align-items:center;gap:.85rem}
.file-summary svg{width:2.25rem;height:2.25rem;flex:none;color:var(--blue)}
.file-summary div{min-width:0}
.file-summary strong{display:block;font-size:.95rem;font-weight:650;unicode-bidi:plaintext}
.file-summary small{color:var(--sub);font-size:.8rem}
.note{margin:1rem 0 0;font-size:.8125rem}
.note:empty{display:none}
.expiry{border-top:1px solid var(--line);padding-top:1rem;margin-top:1.5rem}
.shared{margin-top:1.25rem;min-width:0}
.shared h2{font-size:.875rem;margin:0 0 .45rem;font-weight:650}
.shared pre{white-space:pre-wrap;max-height:18rem;overflow:auto;margin:0;font:inherit;unicode-bidi:plaintext}
.shared .url{display:block;overflow-wrap:anywhere;word-break:break-word;unicode-bidi:isolate}
.shared time{white-space:nowrap}
.copy[hidden]{display:none}
.copy{background:var(--soft);color:var(--ink);border:1px solid var(--line)}
@media(prefers-color-scheme:dark){:root{--ink:#ecf0f7;--sub:#b4c0d1;--bg:#131820;--card:#1e2631;--blue:#9ac2ff;--action:#205bc5;--line:#3c4859;--soft:#252f3d;--ring:#273a57;--shadow:0 16px 52px #0003}}
@media(max-width:24rem){.masthead{margin-bottom:1.25rem}.badge{width:4rem;height:4rem}.badge svg{width:2.75rem;height:2.75rem}}
`

const copyShareJS = `
if (navigator.clipboard && navigator.clipboard.writeText) {
 for (const button of document.querySelectorAll("button[data-copy]")) {
  button.hidden = false;
  button.addEventListener("click", async () => {
   const status = document.getElementById("copy-status");
   const source = document.getElementById(button.dataset.copy);
   try {
    await navigator.clipboard.writeText(source.textContent);
    status.textContent = "Copied.";
   } catch (_) {
    status.textContent = "Could not access the clipboard. Select the content to copy it.";
   }
  });
 }
}
`

const uploadProgressJS = `
(() => {
 const form = document.getElementById("upload-form");
 const button = document.getElementById("upload-send");
 const status = document.getElementById("upload-status");
 let sending = false;
 form.addEventListener("submit", event => {
  if (sending) {
   event.preventDefault();
   return;
  }
  if (event.defaultPrevented || !form.checkValidity()) return;
  sending = true;
  button.disabled = true;
  status.textContent = "Sending file… Waiting for the receiving device to confirm.";
 });
 window.addEventListener("pageshow", () => {
  sending = false;
  button.disabled = false;
  status.textContent = "";
 });
})();
`

var sharePage = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Upload}}Send a file{{else if .Content}}Receive shared content{{else}}Receive a file{{end}} · Device Share</title>
<style>` + shareCSS + `</style>
<main>
 <header class="masthead"><span class="brand">Device Share</span><span class="capability">Temporary link</span></header>
 <div class="badge" aria-hidden="true"><svg viewBox="0 0 64 64" fill="none" stroke="currentColor" stroke-width="2"><circle cx="32" cy="32" r="28" opacity=".25"/><circle cx="32" cy="32" r="20" opacity=".5"/><circle cx="32" cy="32" r="11"/><circle cx="32" cy="32" r="3" fill="currentColor" stroke="none"/></svg></div>
 {{if eq .UploadState "received"}}
 <h1>File received</h1><p>The receiving device saved the file. This link cannot accept another one.</p>
 {{else if eq .UploadState "expired"}}
 <h1>Upload link expired or stopped</h1><p>Ask the sender for a new upload link.</p>
 {{else if eq .UploadState "used"}}
 <h1>Upload link already used</h1><p>Ask the sender for a new link if you need to send another file.</p>
 {{else if eq .UploadState "busy"}}
 <h1>Another upload is in progress</h1><p>This request did not send your file. Check the link again after the other upload finishes.</p>
 <a class="action" href="?">Check upload link</a>
 {{else if eq .UploadState "invalid"}}
 <h1>Choose one file</h1><p>This request did not save a file. Return to the form and select one file to send.</p>
 <a class="action" href="?">Return to upload form</a>
 {{else if eq .UploadState "too-large-or-interrupted"}}
 <h1>File not received</h1><p>The upload was interrupted or exceeded 64 MiB. Check the file size and your connection before trying again.</p>
 <a class="action" href="?">Return to upload form</a>
 {{else if eq .UploadState "storage"}}
 <h1>Upload could not be confirmed</h1><p>Check with the receiving device before trying again.</p>
 {{else if .Upload}}
 <h1>Send a file</h1><p>Choose one file up to 64 MiB to send to the device that shared this link.</p>
 <form method="post" enctype="multipart/form-data" id="upload-form"><label for="file">File to send</label><input id="file" name="file" type="file" required><button id="upload-send" class="action" type="submit">Send file</button></form>
 <p id="upload-status" class="note" role="status"></p>
 <script>` + uploadProgressJS + `</script>
 <p class="note">This temporary link accepts one file.</p>
 {{else if .Content}}
 <h1>Shared with you</h1><p>View the content below. Nothing opens or downloads until you choose it.</p>
 {{if .Content.Text}}<section class="shared" aria-labelledby="text-title">
  <h2 id="text-title">Text</h2>
  <pre class="file" tabindex="0"><span id="shared-text">{{.Content.Text}}</span></pre>
  <button class="action copy" type="button" data-copy="shared-text" hidden>Copy text</button>
 </section>{{end}}
 {{if .Content.URL}}<section class="shared" aria-labelledby="link-title">
  <h2 id="link-title">Link</h2>
  <div class="file"><bdi class="url" id="shared-url">{{.Content.URL}}</bdi></div>
  <a class="action" href="{{.Content.URL}}" target="_blank" rel="noopener noreferrer">Open link</a>
  <button class="action copy" type="button" data-copy="shared-url" hidden>Copy link</button>
 </section>{{end}}
 {{if or .Content.Text .Content.URL}}
 <p id="copy-status" class="note" role="status">You can select the content to copy it manually.</p>
 <script>` + copyShareJS + `</script>
 {{end}}
 {{if .Name}}<section class="shared" aria-labelledby="file-title">
  <h2 id="file-title">File</h2><div class="file file-summary"><svg aria-hidden="true" viewBox="0 0 32 32" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M9 3h10l6 6v19H7V5a2 2 0 0 1 2-2Z"/><path d="M19 3v7h6M11 16h10M11 21h7"/></svg><div><strong>{{.Name}}</strong><small>{{.Size}} bytes</small></div></div>
  {{if and .Limited (not .Remaining)}}
  <p class="note">No file download attempts remain. Ask the sender for a new link.</p>
  {{else}}
  <a class="action" href="?download=1">Download file</a>
  {{if .Limited}}<p class="note">Download attempts left: {{.Remaining}}. An interrupted download still counts.</p>{{end}}
  {{end}}
 </section>{{end}}
 <p class="note expiry">Expires at <time datetime="{{.Content.Expires.UTC.Format "2006-01-02T15:04:05Z"}}">{{.Content.Expires.UTC.Format "15:04:05"}} UTC</time>, or sooner if the sender stops sharing.</p>
 {{else if .Exhausted}}
 <h1>Download unavailable</h1><p>This link has no download attempts left. Ask the sender for a new link.</p>
 {{else}}
 <h1>Receive a file</h1><p>A device has shared this file with you.</p>
 <div class="file file-summary"><svg aria-hidden="true" viewBox="0 0 32 32" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M9 3h10l6 6v19H7V5a2 2 0 0 1 2-2Z"/><path d="M19 3v7h6M11 16h10M11 21h7"/></svg><div><strong>{{.Name}}</strong><small>{{.Size}} bytes</small></div></div>
 <a class="action" href="?download=1">Download file</a>
 {{if .Remaining}}<p class="note">Download attempts left: {{.Remaining}}. Starting a download uses one attempt, even if it is interrupted.</p>{{end}}
 <p class="note">Only open files you trust.</p>
 {{end}}
 {{if and (not .Content) (not .Expires.IsZero)}}
 <p class="note expiry">Expires at <time datetime="{{.Expires.UTC.Format "2006-01-02T15:04:05Z"}}">{{.Expires.UTC.Format "15:04:05"}} UTC</time>, or sooner if the sender stops sharing.</p>
 {{end}}
</main></html>`))

func pageHeaders(w http.ResponseWriter) {
	digest := sha256.Sum256([]byte(shareCSS))
	w.Header().Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; style-src 'sha256-%s'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'", base64.StdEncoding.EncodeToString(digest[:])))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

type pageData struct {
	Upload, Exhausted bool
	UploadState       string
	Limited           bool
	Content           *contentPreview
	Name              string
	Size              int64
	Remaining         uint64
	Expires           time.Time
}

func renderPage(w http.ResponseWriter, upload bool, name string, size int64, deadline time.Time) {
	pageHeaders(w)
	if upload {
		digest := sha256.Sum256([]byte(uploadProgressJS))
		w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; script-src 'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'")
	}
	_ = sharePage.Execute(w, pageData{Upload: upload, Name: name, Size: size, Expires: deadline})
}

func renderLimitedPage(w http.ResponseWriter, r *http.Request, name string, size int64, remaining uint64, deadline time.Time) {
	w.Header().Del("Content-Disposition")
	pageHeaders(w)
	if remaining == 0 {
		w.WriteHeader(http.StatusGone)
	}
	if r.Method != http.MethodHead {
		_ = sharePage.Execute(w, pageData{Exhausted: remaining == 0, Name: name, Size: size, Remaining: remaining, Expires: deadline})
	}
}

func renderContentPage(w http.ResponseWriter, r *http.Request, data pageData) {
	pageHeaders(w)
	digest := sha256.Sum256([]byte(copyShareJS))
	w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; script-src 'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'")
	if r.Method != http.MethodHead {
		_ = sharePage.Execute(w, data)
	}
}

// Form navigations get styled results. Requests that do not
// explicitly accept HTML keep their existing plain-text response.
func wantsUploadHTML(r *http.Request) bool {
	for _, option := range strings.Split(r.Header.Get("Accept"), ",") {
		kind, parameters, err := mime.ParseMediaType(strings.TrimSpace(option))
		if err != nil || kind != "text/html" {
			continue
		}
		quality := 1.0
		if q, ok := parameters["q"]; ok {
			quality, err = strconv.ParseFloat(q, 64)
			if err != nil {
				continue
			}
		}
		if quality > 0 && quality <= 1 {
			return true
		}
	}
	return false
}

func renderUploadResult(w http.ResponseWriter, deadline time.Time, status int, state string) {
	pageHeaders(w)
	// Result documents have no form. Their retry links need not disclose
	// the capability in a referrer; the fresh form sets its own policy.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = sharePage.Execute(w, pageData{Upload: true, UploadState: state, Expires: deadline})
}
