#!/usr/bin/env python3
"""Verify the static landing page's local assets, navigation, and safe links."""
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
REPO = "https://github.com/moneytosms/MeDrop"
RELEASE = REPO + "/releases/tag/v0.1.0-preview.7"
DOWNLOAD = REPO + "/releases/download/v0.1.0-preview.7/MeDrop-0.1.0-preview.7-debug.apk"
CHECKSUM = REPO + "/releases/download/v0.1.0-preview.7/SHA256SUMS"


class Page(HTMLParser):
    def __init__(self):
        super().__init__()
        self.ids = set()
        self.links = []
        self.assets = []
        self.images = 0
        self.scripts = []
        self.inside_script = False
        self.words = 0
        self.text = []

    def handle_starttag(self, tag, attributes):
        attrs = dict(attributes)
        ident = attrs.get("id")
        if ident:
            assert ident not in self.ids, f"duplicate id {ident}"
            self.ids.add(ident)
        if tag == "a":
            href = attrs.get("href", "")
            assert href, "empty or missing link"
            self.links.append(href)
        if tag in ("img", "link", "script"):
            self.assets.append(attrs.get("href" if tag == "link" else "src", ""))
        assert not any(name.startswith("on") for name in attrs), "inline event handler"
        if tag == "script":
            assert attrs.get("src") in ("assets/demo.js", "assets/downloads.js") and "defer" in attrs, "unexpected script"
            self.scripts.append(attrs["src"])
            self.inside_script = True
        if tag == "img":
            assert "alt" in attrs, "image without alternative text"
            self.images += 1
        assert tag not in ("iframe", "embed", "object", "form"), (
            f"unexpected active/embedded content {tag}"
        )

    def handle_endtag(self, tag):
        if tag == "script":
            self.inside_script = False

    def handle_data(self, data):
        assert not self.inside_script or not data.strip(), "inline script body"
        self.words += len(data.split())
        if not self.inside_script:
            self.text.append(data)


page = Page()
page.feed((ROOT / "index.html").read_text())
for href in page.links:
    if href.startswith("#"):
        assert href[1:] in page.ids, f"broken anchor {href}"
    elif href == "assets/home-preview.webp":
        assert (ROOT / href).is_file(), "missing full-size screenshot"
    else:
        url = urlsplit(href)
        assert url.scheme == "https" and url.netloc == "github.com", f"unexpected external link {href}"
        assert href == REPO or href.startswith((REPO + "/", REPO + "#")), f"link leaves repo {href}"

for path in page.assets:
    assert path.startswith("assets/"), f"nonlocal asset {path}"
    asset = (ROOT / path).resolve()
    assert asset.is_relative_to(ROOT / "assets") and asset.is_file(), f"missing local file {path}"
assert page.images > 0
assert page.scripts == ["assets/demo.js", "assets/downloads.js"], "expected local scripts only"
assert all(url in page.links for url in (RELEASE, DOWNLOAD, CHECKSUM)), "preview release or checksum link missing"
html = (ROOT / "index.html").read_text()
visible = " ".join(page.text).lower()
assert "to be filled" not in visible, "placeholder text leaked onto page"
for jargon in ("listener", "endpoint", "peer", "loopback", "synthetic", "qualification", "provenance"):
    assert jargon not in visible, f"avoid technical word on landing page: {jargon}"
assert "Preview 7." in html and "Android 11+ to receive." in html and "Use disposable data only." in html and "deletes app data" in html, "preview limits missing"
assert "one home screen" in html and "One Receiving switch" in html and "right-click menu" in html, "current home flow missing"
assert "not yet been tried by hand on two real devices." in html, "real-device limit missing"
assert "inbound crash confirmed." not in html and 'class="button primary download-apk"' in html, "preview7 testing APK action missing"
package_root = REPO + "/releases/download/v0.1.0-preview.7/"
cli = ["device-share-0.1.0-preview.7-" + target + (".tar.gz" if target.startswith("linux") else ".zip")
       for target in ("linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64", "windows-arm64")]
desktop = ["device-share-desktop-0.1.0-preview.7-" + target + ".zip"
           for target in ("linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64")]
assert package_root + "release-provenance.json" in page.links
assert package_root + "android-preview-provenance.json" in page.links
assert "Trust is always explicit." in html and "files from others ask first." in html, "pairing and approval copy missing"
assert 'width="1200" height="520" alt="MeDrop home screen showing sample devices' in html, "screenshot geometry/alt missing"
packages = {DOWNLOAD, *(package_root + name for name in cli + desktop)}
assert packages <= set(page.links), "incomplete platform download matrix"
for doc in ("README.md", "docs/DOWNLOADS.md"):
    content = (ROOT.parent / doc).read_text()
    assert "to be filled" not in content.lower(), f"{doc} still has placeholder text"
    assert all(link in content for link in packages), f"{doc} missing a package link"
    assert package_root + "install.sh" in content, f"{doc} missing installer command"
assert "to be filled" not in (ROOT.parent / "docs/USAGE.md").read_text().lower(), "docs/USAGE.md still has placeholder text"
assert package_root + "install.sh" in (ROOT / "index.html").read_text(), "installer command missing"
for path in ("docs/USAGE.md", "docs/TESTING.md", "docs/RELEASE-PREVIEW.md", "docs/DOWNLOADS.md"):
    assert f"{REPO}/blob/main/{path}" in page.links, f"missing guide {path}"
print(f"Landing page: {len(page.links)} safe links, {len(page.ids)} unique IDs, {len(page.assets)} local asset references passed; {page.words} visible words.")
