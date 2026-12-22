#!/usr/bin/env python3
"""Create or verify a deterministic, local RC inventory and SHA-256 manifest.

This is an artifact integrity and declared-source inventory helper, not a
signer, malware scanner, complete resolved SBOM, or release publisher.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tarfile
import tempfile
import unicodedata
from zipfile import BadZipFile, ZipFile

MANIFEST = "RC-MANIFEST.json"
SUMS = "SHA256SUMS"
VERSION = re.compile(r"(?:[0-9][A-Za-z0-9._-]{0,63}|rc-[0-9a-f]{40})\Z")
HASH = re.compile(r"[0-9a-f]{64}\Z")
COMMIT = re.compile(r"[0-9a-f]{40}(?:[0-9a-f]{24})?\Z")
MAX_ASSET = 2 << 30
MAX_TOTAL = 4 << 30
MAX_METADATA = 8 << 20
MAX_ARCHIVE_ENTRIES = 50000
MAX_ARCHIVE_EXPANDED = 4 << 30
COMMANDS = ("share", "shared", "share-lan", "share-pair")
TARGETS = tuple(f"{system}-{arch}" for system in ("linux", "darwin", "windows") for arch in ("amd64", "arm64"))
DENIED_COMPONENTS = {
    ".git", ".hg", ".svn", ".gradle", ".cache", ".codex", ".agents", ".aws", ".ssh",
    ".npm", ".pnpm-store", "node_modules", "__pycache__", "gocache", "gopath",
    "coverage", "playwright-report", "test-results", ".idea", ".vscode",
}
DENIED_FILENAMES = {
    ".env", ".npmrc", ".netrc", ".ds_store", "thumbs.db", "local.properties", "credentials", "credentials.json",
    "secrets.json", "service-account.json", "id_rsa", "id_ed25519",
    "identity.key", "identity.pem", "control.token", "debug.keystore", "release.keystore",
}
DENIED_SUFFIXES = (".key", ".pem", ".jks", ".keystore", ".p12", ".pfx", ".kdbx")


def canonical(value):
    return (json.dumps(value, sort_keys=True, indent=2, ensure_ascii=True, allow_nan=False) + "\n").encode("ascii")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def checked_version(version):
    if not VERSION.fullmatch(version) or ".." in version or version.endswith("."):
        raise ValueError("provide a safe, versioned release identifier")
    return version


def allowed_assets(version):
    assets = {}
    for target in TARGETS:
        system, arch = target.split("-")
        suffix = "tar.gz" if system == "linux" else "zip"
        assets[f"device-share-{version}-{target}.{suffix}"] = ("cli", target, suffix)
        if system == "linux":
            # Keep the exact stage version or Debian's conventional rc spelling.
            for deb_version in {version, version.replace("-", "~", 1)}:
                assets[f"device-share_{deb_version}_{arch}.deb"] = ("cli", target, "deb")
        stem = f"device-share-desktop-{version}-{target}"
        for desktop_suffix in {
            "linux": ("tar.gz", "zip", "AppImage"),
            "darwin": ("zip", "dmg", "pkg"),
            "windows": ("zip", "exe", "msi"),
        }[system]:
            assets[f"{stem}.{desktop_suffix}"] = ("desktop", target, desktop_suffix)
    for variant in ("debug", "unsigned", "release"):
        assets[f"device-share-android-{version}-{variant}.apk"] = ("android", variant, "apk")
    return assets


def read_regular(path, limit):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_size > limit:
        raise ValueError("expected a bounded regular metadata file")
    with path.open("rb") as stream:
        before = os.fstat(stream.fileno())
        if not os.path.samestat(info, before) or before.st_size != info.st_size:
            raise ValueError("metadata file changed while opening")
        data = stream.read(limit + 1)
        after = os.fstat(stream.fileno())
    current = path.lstat()
    if (len(data) > limit or len(data) != before.st_size
            or not os.path.samestat(before, after) or not os.path.samestat(after, current)
            or (before.st_size, before.st_mtime_ns, before.st_ctime_ns)
            != (after.st_size, after.st_mtime_ns, after.st_ctime_ns)
            or (after.st_size, after.st_mtime_ns, after.st_ctime_ns)
            != (current.st_size, current.st_mtime_ns, current.st_ctime_ns)):
        raise ValueError("metadata file changed during read")
    return data


def member_path(name):
    if len(name) > 2048 or not name or name.startswith("/") or "\\" in name or ":" in name or "\x00" in name:
        raise ValueError("archive contains an unsafe member path")
    parts = name.rstrip("/").split("/")
    if any(not part or part in (".", "..") or part.rstrip(" .") != part
           or any(unicodedata.category(c) in ("Cc", "Cf", "Cs") for c in part)
           or re.fullmatch(r"(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])", part.split(".", 1)[0], re.I)
           for part in parts):
        raise ValueError("archive contains an unsafe member path")
    for part in parts:
        lower = part.casefold()
        if (lower in DENIED_COMPONENTS or lower in DENIED_FILENAMES or lower.startswith(".env.")
                or lower.endswith(DENIED_SUFFIXES)):
            raise ValueError("archive contains a forbidden cache/credential member name")
    return "/".join(parts)


def cli_expected(name, fmt):
    stem = name.removesuffix("." + fmt)
    windows = stem.endswith(('-windows-amd64', '-windows-arm64'))
    darwin = stem.endswith(('-darwin-amd64', '-darwin-arm64'))
    suffix = ".exe" if windows else ""
    files = {f"{stem}/bin/{cmd}{suffix}" for cmd in COMMANDS}
    files |= {f"{stem}/{doc}" for doc in ("LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt")}
    if fmt == "tar.gz":
        files |= {f"{stem}/device-share.service", f"{stem}/user-service.py"}
    if darwin:
        files.add(f"{stem}/dev.deviceshare.daemon.plist")
    if windows:
        files |= {f"{stem}/user-startup.py", f"{stem}/WINDOWS-STARTUP.md"}
    return files, {stem, stem + "/bin"}, stem


def embedded_metadata(name, reader):
    if name.rsplit("/", 1)[-1] not in ("GO-MODULES.txt", "GO-TOOLCHAIN.txt"):
        return None
    data = reader.read(2 * MAX_METADATA + 1)
    if len(data) > 2 * MAX_METADATA:
        raise ValueError("embedded build inventory too large")
    return {"path": name, "bytes": len(data), "sha256": sha(data)}


def archive_scan(stream, name, role, fmt):
    expected, dirs, _ = cli_expected(name, fmt) if role == "cli" else (None, None, None)
    files, seen, folded = set(), set(), set()
    embedded = []
    total = 0

    def register(raw_name, size, directory):
        nonlocal total
        normalized = member_path(raw_name)
        folded_name = normalized.casefold()
        if normalized in seen or folded_name in folded or len(seen) >= MAX_ARCHIVE_ENTRIES:
            raise ValueError("archive contains duplicate/conflicting or excessive entries")
        seen.add(normalized)
        folded.add(folded_name)
        if size < 0 or (directory and size != 0):
            raise ValueError("archive member size is invalid")
        total += size
        if total > MAX_ARCHIVE_EXPANDED:
            raise ValueError("archive expanded size exceeds staging limit")
        if expected is not None and normalized not in (dirs if directory else expected):
            raise ValueError("unexpected member in CLI release archive")
        if not directory:
            files.add(normalized)
        return normalized

    stream.seek(0)
    if fmt in ("zip", "apk"):
        with ZipFile(stream) as archive:
            for entry in archive.infolist():
                if entry.orig_filename != entry.filename or entry.flag_bits & 1:
                    raise ValueError("archive contains an invalid name or encrypted member")
                directory = entry.is_dir()
                mode = entry.external_attr >> 16
                kind = stat.S_IFMT(mode)
                if entry.create_system == 3 and kind not in (0, stat.S_IFDIR if directory else stat.S_IFREG):
                    raise ValueError("archive contains a linked or special member")
                normalized = register(entry.filename, entry.file_size, directory)
                if role == "cli" and not directory and normalized.rsplit("/", 1)[-1] in ("GO-MODULES.txt", "GO-TOOLCHAIN.txt"):
                    if entry.file_size > 2 * MAX_METADATA:
                        raise ValueError("embedded build inventory too large")
                    with archive.open(entry) as member:
                        embedded.append(embedded_metadata(normalized, member))
    else:
        with tarfile.open(fileobj=stream, mode="r|gz") as archive:
            for entry in archive:
                if not entry.isdir() and not entry.isfile():
                    raise ValueError("archive contains a linked or special member")
                normalized = register(entry.name, entry.size, entry.isdir())
                if role == "cli" and entry.isfile() and normalized.rsplit("/", 1)[-1] in ("GO-MODULES.txt", "GO-TOOLCHAIN.txt"):
                    if entry.size > 2 * MAX_METADATA:
                        raise ValueError("embedded build inventory too large")
                    with archive.extractfile(entry) as member:
                        embedded.append(embedded_metadata(normalized, member))
    file_names = {path.casefold() for path in files}
    for path in seen:
        parts = path.casefold().split("/")
        if any("/".join(parts[:i]) in file_names for i in range(1, len(parts))):
            raise ValueError("archive member conflicts with a parent file")
    if expected is not None and files != expected:
        raise ValueError("missing CLI release archive member")
    if not files:
        raise ValueError("archive contains no files")
    if fmt == "apk" and not {"AndroidManifest.xml", "classes.dex"} <= files:
        raise ValueError("APK is missing basic application entries")
    return {
        "member_scan": "exact_cli_layout" if expected is not None else "safe_names_and_regular_entries",
        "members": len(seen), "declared_expanded_bytes": total,
        **({"embedded_build_inventory": sorted(embedded, key=lambda row: row["path"])} if embedded else {}),
    }


def opaque_scan(stream, fmt, size):
    stream.seek(0)
    prefix = stream.read(8)
    expected = {"deb": b"!<arch>\n", "AppImage": b"\x7fELF", "exe": b"MZ",
                "msi": bytes.fromhex("d0cf11e0a1b11ae1"), "pkg": b"xar!"}
    if fmt == "dmg":
        if size < 512:
            raise ValueError("invalid DMG container header")
        stream.seek(-512, os.SEEK_END)
        if stream.read(4) != b"koly":
            raise ValueError("invalid DMG container header")
    elif not prefix.startswith(expected[fmt]):
        raise ValueError("asset has an unexpected container header")
    return {"member_scan": "opaque_container_requires_native_inspection"}


def inspect_asset(path, spec):
    role, target, fmt = spec
    initial = path.lstat()
    if not stat.S_ISREG(initial.st_mode) or not 0 < initial.st_size <= MAX_ASSET:
        raise ValueError("asset is not a bounded ordinary file")
    with path.open("rb") as stream:
        before = os.fstat(stream.fileno())
        if not os.path.samestat(initial, before) or before.st_size != initial.st_size:
            raise ValueError("asset changed while opening")
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
        metadata = (archive_scan(stream, path.name, role, fmt)
                    if fmt in ("zip", "tar.gz", "apk") else opaque_scan(stream, fmt, before.st_size))
        after = os.fstat(stream.fileno())
        current = path.lstat()
        if (not os.path.samestat(before, after) or not os.path.samestat(after, current)
                or (before.st_size, before.st_mtime_ns, before.st_ctime_ns)
                != (after.st_size, after.st_mtime_ns, after.st_ctime_ns)
                or (after.st_size, after.st_mtime_ns, after.st_ctime_ns)
                != (current.st_size, current.st_mtime_ns, current.st_ctime_ns)):
            raise ValueError("asset changed during inventory")
    return {"name": path.name, "role": role, "target_or_variant": target, "format": fmt,
            "bytes": before.st_size, "sha256": digest, "signature_status": "not_checked",
            "target_status": "filename_declared_not_verified", **metadata}


def scan_stage(stage, version, verifying=False):
    if not stat.S_ISDIR(stage.lstat().st_mode):
        raise ValueError("stage must be a real directory")
    allowed = allowed_assets(version)
    paths = {entry.name: entry for entry in stage.iterdir()}
    if len(paths) > 128 or len({name.casefold() for name in paths}) != len(paths):
        raise ValueError("too many or conflicting staging paths")
    assets, sidecars = {}, {}
    reserved = {MANIFEST, SUMS}
    # Reject every unexpected name/type before opening any staged asset.
    for name, path in sorted(paths.items()):
        if not stat.S_ISREG(path.lstat().st_mode):
            raise ValueError("stage may contain only ordinary flat files, no links or directories")
        if name in reserved:
            if not verifying:
                raise ValueError("manifest output already exists")
        elif name in allowed:
            assets[name] = path
        elif name.endswith(".sha256") and name[:-7] in allowed:
            sidecars[name] = path
        else:
            raise ValueError("stage contains an unexpected payload name")
    if verifying and not reserved <= set(paths):
        raise ValueError("stage manifest or checksum list missing")
    if not assets or any(name[:-7] not in assets for name in sidecars):
        raise ValueError("stage needs assets and sidecars must match selected asset names")
    if sum(path.lstat().st_size for path in assets.values()) > MAX_TOTAL:
        raise ValueError("stage exceeds total artifact size limit")
    rows = [inspect_asset(assets[name], allowed[name]) for name in sorted(assets)]
    by_name = {row["name"]: row for row in rows}
    checks = []
    for name, path in sorted(sidecars.items()):
        target = by_name[name[:-7]]
        expected = f'{target["sha256"]}  {target["name"]}\n'.encode("ascii")
        data = read_regular(path, 512)
        if data != expected:
            raise ValueError("existing artifact checksum sidecar differs")
        checks.append({"name": name, "asset": target["name"], "bytes": len(data), "sha256": sha(data)})
    if {entry.name for entry in stage.iterdir()} != set(paths):
        raise ValueError("stage paths changed during scan")
    return rows, checks


def git(root, *args):
    result = subprocess.run(["git", "-C", str(root), *args], stdin=subprocess.DEVNULL,
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                            check=True, timeout=15)
    if len(result.stdout) > MAX_METADATA:
        raise ValueError("source metadata response exceeded its limit")
    return result.stdout


def source_blob(root, commit, path):
    data = git(root, "show", commit + ":" + path)
    if len(data) > MAX_METADATA:
        raise ValueError("source metadata file exceeded its limit")
    return data


def go_inventory(data):
    # Parse the exact committed go.mod using Go's own offline parser. This
    # does not run go list/build/download and does not resolve a build graph.
    with tempfile.TemporaryDirectory(prefix="rc-gomod-") as folder:
        path = Path(folder) / "go.mod"
        path.write_bytes(data)
        env = dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off", GOSUMDB="off",
                   GOWORK="off", GOENV="off", GOFLAGS="", GOTELEMETRY="off")
        result = subprocess.run(["go", "mod", "edit", "-json", path], cwd=folder,
                                env=env, check=True, stdin=subprocess.DEVNULL,
                                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=15)
    meta = json.loads(result.stdout)
    replacements = meta.get("Replace") or []
    for row in replacements:
        path = row["New"]["Path"]
        if os.path.isabs(path) or re.match(r"^[A-Za-z]:", path):
            raise ValueError("absolute local module replacements are not release metadata")
    return {"module": meta["Module"]["Path"], "declared_go": meta.get("Go"),
            "declared_toolchain": meta.get("Toolchain"),
            "requirements": sorted(meta.get("Require") or [], key=lambda row: (row["Path"], row["Version"])),
            "replacements": sorted(replacements, key=lambda row: (row["Old"]["Path"], row["Old"].get("Version", ""))),
            "exclusions": sorted(meta.get("Exclude") or [], key=lambda row: (row["Path"], row["Version"])),
            "tool_directives": sorted(meta.get("Tool") or [], key=lambda row: json.dumps(row, sort_keys=True))}


def npm_inventory(data):
    lock = json.loads(data)
    if lock.get("lockfileVersion") != 3 or not isinstance(lock.get("packages"), dict):
        raise ValueError("unsupported npm lock metadata format")
    packages = []
    for locator, item in sorted(lock["packages"].items()):
        if not locator:
            continue
        if not locator.startswith("node_modules/") or item.get("link"):
            raise ValueError("unexpected linked npm lock locator")
        package_name = r"(?:@[A-Za-z0-9._-]+/)?[A-Za-z0-9._-]+"
        if (not re.fullmatch(r"node_modules/" + package_name + r"(?:/node_modules/" + package_name + r")*", locator)
                or any(part in (".", "..") for part in locator.split("/"))):
            raise ValueError("unexpected npm lock locator")
        name = item.get("name", locator.rsplit("node_modules/", 1)[-1])
        version = item.get("version")
        if (not isinstance(version, str) or not re.fullmatch(r"[0-9][A-Za-z0-9.+_-]{0,127}", version)
                or not isinstance(name, str) or not re.fullmatch(r"(?:@[A-Za-z0-9._-]+/)?[A-Za-z0-9._-]+", name)
                or any(ord(c) < 32 or ord(c) == 127 for c in locator)):
            raise ValueError("unsupported npm version/name metadata; inspect the lock")
        row = {"locator": locator, "name": name, "version": version, "dev": bool(item.get("dev")),
               "optional": bool(item.get("optional"))}
        integrity = item.get("integrity")
        if isinstance(integrity, str) and re.fullmatch(r"sha(?:256|384|512)-[A-Za-z0-9+/=]+", integrity):
            row["integrity"] = integrity
        license_hint = item.get("license")
        if isinstance(license_hint, str) and re.fullmatch(r"[A-Za-z0-9 .+()_-]{1,128}", license_hint):
            row["declared_license_hint"] = license_hint
        # Do not export resolved registry URLs or authentication information.
        packages.append(row)
    return {"lockfile_version": 3, "packages": packages}


def gradle_inventory(root_build, app_build, workflow, lock_paths):
    plugins = re.findall(r'^\s*id\("([^"]+)"\)\s+version\s+"([^"]+)"', root_build, re.M)
    coordinates = []
    for line in app_build.splitlines():
        match = re.fullmatch(r'\s*(implementation|api|runtimeOnly|compileOnly|testImplementation|androidTestImplementation)\((platform\()?"([^"]+)"\)\)?\s*', line)
        if match:
            if not re.fullmatch(r"[A-Za-z0-9_.-]+:[A-Za-z0-9_.-]+(?::[A-Za-z0-9_.+!-]+)?", match[3]):
                raise ValueError("unsupported Android library coordinate")
            coordinates.append({"configuration": match[1], "coordinate": match[3],
                                "platform_bom": bool(match[2])})
    if not plugins or not coordinates or any(
            not re.fullmatch(r"[A-Za-z0-9_.-]+", name) or not re.fullmatch(r"[A-Za-z0-9_.+-]+", version)
            for name, version in plugins):
        raise ValueError("expected literal Android plugin/library declarations not found")
    local_files = re.findall(r'\bimplementation\(files\("([^"]+)"\)\)', app_build)
    if any(not re.fullmatch(r"libs/[A-Za-z0-9_.-]+\.aar", path) or ".." in path for path in local_files):
        raise ValueError("unexpected local Android binding path")
    sdk = {}
    for key in ("compileSdk", "minSdk", "targetSdk"):
        match = re.search(rf"\b{key}\s*=\s*(\d+)", app_build)
        if match:
            sdk[key] = int(match[1])
    pins = {}
    for var in ("GO_MOBILE_REV", "NDK_REV", "GRADLE_REV", "GRADLE_SHA256"):
        match = re.search(rf"^\s*{var}:\s*([A-Za-z0-9._-]+)\s*$", workflow, re.M)
        if match:
            pins[var] = match[1]
    return {
        "declared_plugins": [{"id": name, "version": version} for name, version in sorted(plugins)],
        "literal_declared_coordinates": sorted(coordinates, key=lambda row: (row["configuration"], row["coordinate"])),
        "declared_local_bindings": sorted(local_files), "declared_sdk": sdk, "declared_ci_toolchain_pins": pins,
        "tracked_gradle_lock_files": lock_paths,
        "resolution_status": "not_resolved_by_this_tool",
    }


def inventory(root):
    if git(root, "status", "--porcelain=v1", "-z", "--untracked-files=all"):
        raise ValueError("release source checkout must be clean, including untracked source")
    commit = git(root, "rev-parse", "HEAD").decode("ascii").strip()
    tree = git(root, "rev-parse", "HEAD^{tree}").decode("ascii").strip()
    if not COMMIT.fullmatch(commit) or not COMMIT.fullmatch(tree):
        raise ValueError("invalid source revision or tree")
    tracked = git(root, "ls-files", "-z").decode("utf-8").rstrip("\0").split("\0")
    locks = sorted(path for path in tracked if path.startswith("mobile/android/")
                   and (path.endswith("/gradle.lockfile") or path.endswith(".lockfile") and "/dependency-locks/" in path))
    notice_paths = sorted(path for path in tracked if
                          path.startswith(("apps/desktop/frontend/public/licenses/", "mobile/android/app/src/main/assets/licenses/")))
    for path in notice_paths:
        member_path(path)
        if not path.lower().endswith((".md", ".txt")):
            raise ValueError("unexpected source notice file format")
    required = {
        "go.mod", "go.sum", "apps/desktop/go.mod", "apps/desktop/go.sum",
        "apps/desktop/frontend/package.json", "apps/desktop/frontend/package-lock.json",
        "mobile/android/build.gradle.kts", "mobile/android/app/build.gradle.kts", "mobile/android/settings.gradle.kts",
        "mobile/android/gradle.properties", "mobile/build-android.sh",
        ".github/workflows/android-check.yml", ".github/workflows/check.yml", "LICENSE", "docs/DEPENDENCIES.md",
    }
    optional_workflows = {".github/workflows/rc-cli.yml", ".github/workflows/rc-desktop.yml"} & set(tracked)
    all_paths = sorted(required | optional_workflows | set(locks) | set(notice_paths))
    if not set(all_paths) <= set(tracked):
        raise ValueError("a required source inventory metadata file is not tracked")
    blobs = {path: source_blob(root, commit, path) for path in all_paths}
    result = {"commit": commit, "tree": tree, "clean_checkout": True,
            "metadata_files": [{"path": path, "bytes": len(blobs[path]), "sha256": sha(blobs[path])} for path in all_paths],
            "go_modules": {path: go_inventory(blobs[path]) for path in ("go.mod", "apps/desktop/go.mod")},
            "npm_lock": npm_inventory(blobs["apps/desktop/frontend/package-lock.json"]),
            "android_declarations": gradle_inventory(
                blobs["mobile/android/build.gradle.kts"].decode("utf-8"),
                blobs["mobile/android/app/build.gradle.kts"].decode("utf-8"),
                blobs[".github/workflows/android-check.yml"].decode("utf-8"), locks),
            "scope": "Declared source module/lock metadata and literal Android declarations; not resolved per-artifact dependency graph or full SBOM."}
    if (git(root, "rev-parse", "HEAD").decode("ascii").strip() != commit
            or git(root, "status", "--porcelain=v1", "-z", "--untracked-files=all")):
        raise ValueError("source checkout changed during inventory")
    return result


def checksum_bytes(rows, sidecars, manifest):
    checks = {row["name"]: row["sha256"] for row in rows + sidecars}
    checks[MANIFEST] = sha(manifest)
    return "".join(f"{digest}  {name}\n" for name, digest in sorted(checks.items())).encode("ascii")


def build_manifest(version, rows, sidecars, source):
    if version.startswith("rc-") and source.get("commit") != version.removeprefix("rc-"):
        raise ValueError("revision-pinned artifact version must match the source commit")
    return {"schema": 1, "version": version, "assets": rows, "existing_checksum_sidecars": sidecars,
            "source_inventory": source,
            "limits": "Checksums are not signatures. Archive name checks are not a secret-content or malware scan. "
                      "Opaque native formats require independent native inspection. Source inventory is not a verified complete SBOM."}


def create(stage, version, source):
    version = checked_version(version)
    rows, sidecars = scan_stage(stage, version)
    value = build_manifest(version, rows, sidecars, inventory(source))
    if {entry.name for entry in stage.iterdir()} != {row["name"] for row in rows + sidecars}:
        raise ValueError("stage paths changed before manifest creation")
    manifest = canonical(value)
    if len(manifest) > MAX_METADATA:
        raise ValueError("release metadata too large")
    with (stage / MANIFEST).open("xb") as stream:
        stream.write(manifest)
    with (stage / SUMS).open("xb") as stream:
        stream.write(checksum_bytes(rows, sidecars, manifest))
    return len(rows)


def verify(stage, version, source=None):
    version = checked_version(version)
    rows, sidecars = scan_stage(stage, version, verifying=True)
    manifest = read_regular(stage / MANIFEST, MAX_METADATA)
    value = json.loads(manifest)
    if canonical(value) != manifest or not isinstance(value, dict) or value.get("schema") != 1 or value.get("version") != version:
        raise ValueError("invalid or noncanonical manifest")
    source_value = value.get("source_inventory")
    if (not isinstance(source_value, dict) or source_value.get("clean_checkout") is not True
            or not COMMIT.fullmatch(str(source_value.get("commit", "")))
            or not COMMIT.fullmatch(str(source_value.get("tree", "")))):
        raise ValueError("invalid source inventory identity")
    expected_source = inventory(source) if source is not None else source_value
    if build_manifest(version, rows, sidecars, expected_source) != value:
        raise ValueError("staged assets or source inventory differ from manifest")
    if read_regular(stage / SUMS, MAX_METADATA) != checksum_bytes(rows, sidecars, manifest):
        raise ValueError("checksum list does not match canonical manifest and assets")
    return len(rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="operation", required=True)
    for operation in ("create", "verify"):
        command = sub.add_parser(operation)
        command.add_argument("version")
        command.add_argument("stage", type=Path)
        command.add_argument("--source", type=Path, required=operation == "create",
                             help="clean source checkout (optional on verification)")
    args = parser.parse_args()
    try:
        if args.operation == "create":
            count = create(args.stage, args.version, args.source)
        else:
            count = verify(args.stage, args.version, args.source)
    except (OSError, ValueError, KeyError, TypeError, BadZipFile, tarfile.TarError,
            subprocess.SubprocessError, UnicodeError) as exc:
        parser.error(str(exc))
    print(f"{args.operation}: {count} asset(s); "
          + ("clean source inventory verified" if args.source else "source checkout not independently checked")
          + "; signatures, full SBOM and native acceptance remain separate.")


if __name__ == "__main__":
    main()
