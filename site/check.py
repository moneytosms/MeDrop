#!/usr/bin/env python3
"""Verify the static landing page's local assets, navigation, and safe links."""
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
REPO = "https://github.com/moneytosms/MeDrop"
RELEASE = REPO + "/releases/tag/v0.1.0-preview.1"
DOWNLOAD = REPO + "/releases/download/v0.1.0-preview.1/MeDrop-0.1.0-preview.1-debug.apk"
CHECKSUM = REPO + "/releases/download/v0.1.0-preview.1/SHA256SUMS"


class Page(HTMLParser):
    def __init__(self):
        super().__init__()
        self.ids = set()
        self.links = []
        self.assets = []
        self.images = 0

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
        if tag in ("img", "link"):
            self.assets.append(attrs.get("src" if tag == "img" else "href", ""))
        if tag == "img":
            assert "alt" in attrs, "image without alternative text"
            self.images += 1
        assert tag not in ("script", "iframe", "embed", "object", "form"), (
            f"unexpected active/embedded content {tag}"
        )


page = Page()
page.feed((ROOT / "index.html").read_text())
for href in page.links:
    if href.startswith("#"):
        assert href[1:] in page.ids, f"broken anchor {href}"
    else:
        url = urlsplit(href)
        assert url.scheme == "https" and url.netloc == "github.com", f"unexpected external link {href}"
        assert href == REPO or href.startswith((REPO + "/", REPO + "#")), f"link leaves repo {href}"

for path in page.assets:
    assert path.startswith("assets/"), f"nonlocal asset {path}"
    asset = (ROOT / path).resolve()
    assert asset.is_relative_to(ROOT / "assets") and asset.is_file(), f"missing local file {path}"
assert page.images > 0
assert all(url in page.links for url in (RELEASE, DOWNLOAD, CHECKSUM)), "preview release or checksum link missing"
for path in ("docs/USAGE.md", "docs/TESTING.md", "docs/RELEASE-PREVIEW.md"):
    assert f"{REPO}/blob/main/{path}" in page.links, f"missing guide {path}"
print(f"Landing page: {len(page.links)} safe links, {len(page.ids)} unique IDs, {len(page.assets)} local asset references passed.")
