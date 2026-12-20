#!/usr/bin/env python3
"""Create a deterministic source-only ZIP without local settings, binaries or caches."""

from pathlib import Path
import argparse
import os
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
ALLOWED_DIRS = {".github", "apps", "benchmarks", "cmd", "docs", "internal", "mobile", "packaging", "scripts", "tests"}
SKIP_DIRS = {".git", ".gradle", ".idea", ".kotlin", "build", "bin", "dist", "node_modules", "__pycache__"}
TEXT_EXT = {".go", ".md", ".mod", ".sum", ".py", ".sh", ".json", ".toml", ".xml", ".plist", ".service", ".yml", ".yaml", ".properties", ".kts", ".kt", ".java", ".ts", ".tsx", ".js", ".css", ".html", ".ps1", ".swift"}
SPECIAL = {"LICENSE", ".gitignore"}

def files():
    for folder, dirs, names in os.walk(ROOT):
        rel = Path(folder).relative_to(ROOT)
        dirs[:] = sorted(d for d in dirs
            if d not in SKIP_DIRS and (rel.parts or d in ALLOWED_DIRS)
            and not (Path(folder) / d).is_symlink())
        for name in sorted(names):
            path = Path(folder) / name
            if path.is_symlink() or (path.suffix not in TEXT_EXT and name not in SPECIAL):
                continue
            if name in {"local.properties", "google-services.json", "key.properties"} or name.startswith(".env"):
                continue
            yield path

def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("output", type=Path)
    args = ap.parse_args()
    if args.output.resolve().is_relative_to(ROOT):
        ap.error("write the ZIP outside the source tree")
    chosen = sorted(files())
    assert all((ROOT / f).exists() for f in ("SPEC.md", "README.md", "go.mod"))
    with ZipFile(args.output, "w") as z:
        for p in chosen:
            header = ZipInfo("device-share/" + p.relative_to(ROOT).as_posix(), date_time=(2026, 1, 1, 0, 0, 0))
            header.create_system = 3
            header.external_attr = (0o100755 if p.stat().st_mode & 0o111 else 0o100644) << 16
            z.writestr(header, p.read_bytes(), compress_type=ZIP_DEFLATED, compresslevel=9)
    with ZipFile(args.output, "r") as z:
        assert z.testzip() is None
        assert len(z.namelist()) == len(chosen)
    print(f"{len(chosen)} source files, {args.output.stat().st_size} bytes")

if __name__ == "__main__":
    main()
