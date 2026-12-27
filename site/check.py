#!/usr/bin/env python3
"""Check the landing page, the guides and the release links, with no network access.

Browser layout checks are in check-browser.mjs and check-motion.mjs.
"""
import re
import sys
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parent
REPO_ROOT = ROOT.parent
REPO = "https://github.com/moneytosms/MeDrop"
SITE = "https://moneytosms.github.io/MeDrop"
LATEST = REPO + "/releases/latest/download/"
RELEASE_FILES = {
    "MeDrop-mac-arm64.dmg",
    "MeDrop-mac-intel.dmg",
    "MeDrop-windows-x64-setup.exe",
    "MeDrop-linux-x64.AppImage",
    "MeDrop-linux-arm64.AppImage",
    "MeDrop-android.apk",
    "SHA256SUMS",
}
# The apps in the comparison, linked from its sources.
COMPARED = ("https://github.com/localsend/localsend", "https://kdeconnect.kde.org/",
            "https://github.com/schlagmichdoch/PairDrop", "https://github.com/schollz/croc", "https://blip.net/")
INSTALL_SH = "curl -fsSL " + SITE + "/install.sh | sh"
INSTALL_PS1 = "irm " + SITE + "/install.ps1 | iex"
# The room is neutral and warm; colour comes from the pictures. Green means ready or sending.
LIVE_COLORS = {"#2c8a57", "#5fc48c"}
PICTURES = ("lake", "peak", "forest", "ridge", "pond", "print-ridge", "print-sun")
FIRST_LOAD_LIMIT = 400 * 1000
BANNED_WORDS = [
    r"preview", r"testing", r"test build", r"advanced\b", r"daemon", r"peers?\b", r"lan\b",
    r"debug", r"provenance", r"endpoint", r"loopback", r"synthetic", r"qualif",
    r"seamless", r"blazing", r"powerful", r"effortless",
]
EMOJI = re.compile("[\U0001F000-\U0001FAFF\u2600-\u27BF]")
failures = []


def check(condition, message):
    if not condition:
        failures.append(message)


def prose(text):
    """Visible words only: drop code spans, code blocks and HTML tags."""
    text = re.sub(r"```.*?```", " ", text, flags=re.S)
    text = re.sub(r"<code>.*?</code>", " ", text, flags=re.S)
    text = re.sub(r"`[^`]*`", " ", text)
    text = re.sub(r"<[^>]+>", " ", text)
    return text


def check_words(name, text, allow=()):
    lowered = prose(text).lower()
    for word in BANNED_WORDS:
        if word not in allow:
            check(not re.search(r"\b" + word, lowered), f"{name}: banned word '{word}'")
    check("\u2014" not in text and "\u2013" not in text, f"{name}: long dash")
    check(not EMOJI.search(text), f"{name}: emoji")


class Page(HTMLParser):
    def __init__(self):
        super().__init__()
        self.ids = set()
        self.links = []
        self.assets = []
        self.images = []
        self.scripts = []
        self.visible = []
        self.skip = 0
        self.inline = False
        self.code = ""

    def handle_starttag(self, tag, attributes):
        attrs = dict(attributes)
        if attrs.get("id"):
            check(attrs["id"] not in self.ids, f"duplicate id {attrs['id']}")
            self.ids.add(attrs["id"])
        check(not any(name.startswith("on") for name in attrs), f"inline event handler on <{tag}>")
        check(tag not in ("iframe", "embed", "object", "form", "style"), f"unexpected <{tag}>")
        if tag == "a":
            href = attrs.get("href", "")
            check(bool(href), "link without href")
            self.links.append(href)
        if tag == "link":
            self.assets.append(attrs.get("href", ""))
        if tag == "source":
            self.assets.append(attrs.get("srcset", ""))
        if tag == "img":
            check("alt" in attrs, f"image without alt: {attrs.get('src')}")
            check("width" in attrs and "height" in attrs, f"image without size: {attrs.get('src')}")
            self.images.append(attrs.get("src", ""))
            self.assets.append(attrs.get("src", ""))
        if tag == "script":
            self.scripts.append((attrs.get("src"), "defer" in attrs))
            self.assets.append(attrs.get("src", ""))
            self.inline = "src" not in attrs
        if tag == "code":
            self.skip += 1

    def handle_endtag(self, tag):
        if tag == "script":
            self.inline = False
        if tag == "code" and self.skip:
            self.skip -= 1

    def handle_data(self, data):
        if self.inline:
            self.code += data
        elif not self.skip and data.strip():
            self.visible.append(data)


def check_site():
    html = (ROOT / "index.html").read_text()
    page = Page()
    page.feed(html)
    for href in page.links:
        if href.startswith("#"):
            check(href[1:] in page.ids, f"broken anchor {href}")
        else:
            parts = urlsplit(href)
            check(parts.scheme == "https", f"link is not https: {href}")
            check(
                href == REPO or href.startswith((REPO + "/", REPO + "#", SITE + "/")),
                f"link leaves the project: {href}",
            )
    names = ["mark.svg", "site.css", "site.js"] + [f"{name}.webp" for name in PICTURES]
    shipped = sorted(path.name for path in (ROOT / "assets").iterdir())
    check(shipped == sorted(names), f"site/assets holds {shipped}, want {sorted(names)}")
    weight = sum(path.stat().st_size for path in (ROOT / "assets").iterdir()) + len(html.encode())
    check(weight < FIRST_LOAD_LIMIT, f"the whole page weighs {weight} bytes, limit {FIRST_LOAD_LIMIT}")
    for ref in page.assets:
        if not ref:
            continue
        check(not ref.startswith(("http:", "https:", "//")), f"external asset {ref}")
        check((ROOT / ref.split(" ")[0]).is_file(), f"missing local asset {ref}")
    check(page.scripts == [(None, False), ("assets/site.js", True), (None, False)],
          "expected one deferred local script and the two small inline ones of the opening")
    check(INSTALL_SH in html and INSTALL_PS1 in html, "install commands missing or changed")
    check(f'data-command="{INSTALL_SH}"' in html and f'data-command="{INSTALL_PS1}"' in html,
          "install buttons do not carry the commands")
    for name in RELEASE_FILES - {"SHA256SUMS"}:
        check(LATEST + name in page.links, f"download link missing: {name}")
    for link in page.links:
        if link.startswith(LATEST):
            check(link[len(LATEST):] in RELEASE_FILES, f"unknown release file in {link}")
    check_words("index.html", " ".join(page.visible))
    check(not re.search(r"daemon|endpoint|relay|\bNAT\b|\bport\b", " ".join(page.visible), re.I), "index.html: technical word")
    css = (ROOT / "assets/site.css").read_text()
    for color in {c.lower() for c in re.findall(r"#[0-9a-fA-F]{3,6}\b(?=[^{}]*[;}])", css)} - LIVE_COLORS:
        digits = color[1:] if len(color) == 7 else "".join(c * 2 for c in color[1:])
        red, green, blue = (int(digits[k:k + 2], 16) for k in (0, 2, 4))
        check(max(red, green, blue) - min(red, green, blue) <= 48 and blue <= red + 8,
              f"{color} is not a warm neutral: colour comes from the pictures")
    check(not re.search(r"@import|@font-face|url\(", css), "site.css loads something")
    check(not re.search(r"font-weight:\s*(300|700|800|900|bold)", css), "font weight other than 400 to 600")
    for name, body in re.findall(r"@keyframes ([\w-]+) \{((?:[^{}]*\{[^{}]*\})*)[^{}]*\}", css):
        moved = set(re.findall(r"([\w-]+):", body))
        check(moved <= {"transform", "opacity"}, f"@keyframes {name} animates {sorted(moved)}, want transform and opacity only")
    js = (ROOT / "assets/site.js").read_text() + page.code
    check(not re.search(r"fetch\(|XMLHttpRequest|sendBeacon|WebSocket|EventSource|import\(|https?://|readText", js),
          "a script makes requests or reads the clipboard")
    print(f"site: {len(page.links)} links, {len(page.ids)} ids, {len(page.images)} image(s), "
          f"{len(page.visible)} text runs checked")


def check_workflow():
    workflow = (REPO_ROOT / ".github/workflows/pages.yml").read_text()
    triggers = workflow.split("jobs:")[0]
    for path in ("packaging/install.sh", "packaging/install.ps1"):
        check(path in triggers, f"pages.yml does not redeploy on {path}")
        check(f"cp {path} public/" in workflow, f"pages.yml does not publish {path}")
    check("cp site/index.html public/" in workflow and "cp -R site/assets public/assets" in workflow,
          "pages.yml publishes files other than the site")
    print("workflow: install.sh and install.ps1 copied from packaging/")
    check((REPO_ROOT / "packaging/install.sh").is_file(), "packaging/install.sh missing")


def github_slug(heading):
    slug = heading.strip().lower()
    slug = re.sub(r"[^\w\- ]", "", slug)
    return slug.replace(" ", "-")


def anchors_of(path):
    text = path.read_text()
    text = re.sub(r"```.*?```", "", text, flags=re.S)
    return {github_slug(line.lstrip("#")) for line in text.splitlines() if line.startswith("#")}


def check_docs():
    docs = [REPO_ROOT / name for name in (
        "README.md", "SECURITY.md", "docs/CLI-REFERENCE.md", "docs/SPEED.md", "docs/COMPARISON.md",
        "docs/USAGE.md", "docs/DOWNLOADS.md", "docs/releases/v1.0.0.md",
        "apps/desktop/README.md", "mobile/README.md",
    )]
    link = re.compile(r"\]\(([^)\s]+)\)|href=\"([^\"]+)\"")
    for doc in docs:
        text = doc.read_text()
        # The terminal reference lists real command names; the build guides are for developers.
        if doc.name != "CLI-REFERENCE.md" and doc.parent.name not in ("desktop", "mobile"):
            # The release notes name the section "Coming from a preview" by design.
            allow = ("preview",) if doc.name == "v1.0.0.md" else ()
            check_words(doc.relative_to(REPO_ROOT).as_posix(), text, allow)
        limit = {"README.md": 160, "docs/releases/v1.0.0.md": 40, "apps/desktop/README.md": 60,
                 "mobile/README.md": 90}.get(doc.relative_to(REPO_ROOT).as_posix())
        if limit:
            check(len(text.splitlines()) <= limit, f"{doc.name}: over {limit} lines")
        for match in link.finditer(text):
            target = unquote(match.group(1) or match.group(2))
            if target.startswith(("https://github.com/moneytosms/MeDrop/releases/latest/download/")):
                name = target.rsplit("/", 1)[1]
                check(name in RELEASE_FILES, f"{doc.name}: unknown release file {name}")
                continue
            if target.startswith(("https://", "http://", "mailto:")):
                check(target.startswith((REPO, SITE, "https://img.shields.io/", "https://tailscale.com", *COMPARED)), f"{doc.name}: external link {target}")
                continue
            path_part, _, fragment = target.partition("#")
            if path_part:
                resolved = (doc.parent / path_part).resolve()
            else:
                resolved = doc
            check(resolved.exists(), f"{doc.name}: missing {target}")
            if fragment and resolved.is_file() and resolved.suffix == ".md":
                check(fragment in anchors_of(resolved), f"{doc.name}: missing anchor {target}")
    for name in ("docs/RC-STATUS.md", "docs/RELEASE-PREVIEW.md", "docs/TESTING.md",
                 "docs/NEXT-CHECKS.md", "docs/V1-IMPLEMENTATION-MAP.md", "START-HERE.md",
                 "docs/REQUIREMENTS.md", "docs/SCOPE.md", "docs/V1-HARDWARE.md", "docs/plans/README.md",
                 "docs/plans/wave2-browser.md", "docs/plans/wave2-clipboard.md",
                 "docs/plans/wave2-pairing.md", "docs/plans/wave3-cli-tui.md"):
        check(not (REPO_ROOT / name).exists(), f"{name} should be deleted")
    print(f"docs: {len(docs)} files, links and anchors checked")


check_site()
check_workflow()
check_docs()
check_words("site/README.md", (ROOT / "README.md").read_text())

if failures:
    print(f"{len(failures)} check(s) failed:")
    for item in failures:
        print(" -", item)
    sys.exit(1)
print("All static checks passed.")
