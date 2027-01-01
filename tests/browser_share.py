#!/usr/bin/env python3
"""Exercise the public share CLI against real HTTP/TLS sockets on loopback."""
import argparse
import base64
import hashlib
import os
from pathlib import Path
import queue
import ssl
import stat
import subprocess
import tempfile
import threading
import urllib.error
import urllib.request
from contextlib import contextmanager
from concurrent.futures import ThreadPoolExecutor
from urllib.parse import urlsplit
import http.client


@contextmanager
def launch(cli, *args):
    proc = subprocess.Popen([str(cli), "share", *map(str, args)],
                            stdout=subprocess.PIPE, text=True)
    lines = queue.Queue()

    def read():
        for line in proc.stdout:
            lines.put(line.strip())
        lines.put(None)

    thread = threading.Thread(target=read, daemon=True)
    thread.start()

    def link():
        url = lines.get(timeout=8)
        assert url and url.startswith(("http://127.0.0.1:", "https://127.0.0.1:")), url
        return url

    try:
        yield link
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
        thread.join(timeout=2)
        proc.stdout.close()


def check(url, expected, *, tls=None, data=None, headers=None):
    handler = urllib.request.HTTPSHandler(context=tls)
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}), handler)
    try:
        response = client.open(urllib.request.Request(url, data=data, headers=headers or {}), timeout=5)
    except urllib.error.HTTPError as exc:
        response = exc
    with response:
        assert response.status == expected, (expected, response.status)
        return response.read(), response.headers


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--browser", type=Path, help="optional Chromium runtime for actual file input")
    parser.add_argument("--qr-check-jar", type=Path, help="optional pinned ZXing Core 3.5.4 JAR plus JDK to decode the exported QR")
    args = parser.parse_args()
    cli = args.cli.resolve()
    with tempfile.TemporaryDirectory(prefix="device-share-browser-",
                                     ignore_cleanup_errors=True) as directory:
        root = Path(directory)
        uploads = root / "uploads"
        uploads.mkdir()
        file = root / "fixture.bin"
        payload = bytes(range(256)) * 4096
        file.write_bytes(payload)
        with launch(cli, file) as link:
            url = link()
            assert url.startswith("http://")
            body, headers = check(url, 200)
            assert body == payload and "attachment" in headers["Content-Disposition"]
            assert check(url, 206, headers={"Range": "bytes=7-17"})[0] == payload[7:18]
            check(url + "x", 404)
            page, meta = check(url + "?view=1", 200)
            assert b"Receive a file" in page and b"fixture.bin" in page
            assert b'href="?download=1"' in page
            assert "text/html" in meta["Content-Type"] and "Content-Disposition" not in meta
            assert "style-src 'sha256-" in meta["Content-Security-Policy"]
            assert check(url + "?download=1", 200)[0] == payload
            check(url + "x?view=1", 404)

        cert, key = root / "cert.pem", root / "key.pem"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "ec",
                        "-pkeyopt", "ec_paramgen_curve:P-256", "-noenc", "-days", "1",
                        "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-keyout", str(key), "-out", str(cert)], check=True,
                       capture_output=True, timeout=10)
        tls = ssl.create_default_context(cafile=str(cert))
        tls.minimum_version = ssl.TLSVersion.TLSv1_3
        qr = root / "share-code.png"
        for flags in (["--qr", qr], ["--listen", "127.0.0.2:0", "--cert", cert, "--key", key, "--qr", qr]):
            rejected = subprocess.run([cli, "share", *flags, file], capture_output=True, timeout=5)
            assert rejected.returncode != 0 and not rejected.stdout and not qr.exists()
        with launch(cli, "--listen", "127.0.0.1:0", "--cert", cert, "--key", key,
                    "--qr", qr, "--upload-dir", uploads, file) as link:
            download, upload = link(), link()
            assert download.startswith("https://") and upload.startswith("https://")
            assert qr.read_bytes().startswith(bytes([137, 80, 78, 71, 13, 10, 26, 10]))
            if os.name == "posix":
                assert stat.S_IMODE(qr.stat().st_mode) == 0o600
            preview_url = download + "?view=1"
            assert b"Receive a file" in check(preview_url, 200, tls=tls)[0]
            if args.qr_check_jar:
                jar = args.qr_check_jar.resolve(strict=True)
                assert hashlib.sha256(jar.read_bytes()).hexdigest() == "71de5d89341b5fcf5dd89da7f44e84d825d0e084cdf3ec77c9abe26b0f0ceb13"
                sources = Path(__file__).resolve().parents[1] / "mobile/android"
                expected = root / "qr-expected.txt"
                expected.write_text(preview_url + "\n")
                subprocess.run(["javac", "--release", "17", "-cp", str(jar), "-d", str(root),
                                str(sources / "PairQrImageHostTest.java"),
                                str(sources / "app/src/main/java/dev/deviceshare/android/PairQrImage.java")],
                               check=True, timeout=40)
                subprocess.run(["java", "-Djava.awt.headless=true", "-cp", os.pathsep.join((str(root), str(jar))),
                                "dev.deviceshare.android.PairQrImageHostTest", str(qr), str(expected)], check=True, timeout=20)
            original = qr.read_bytes()
            existing = subprocess.run([cli, "share", "--listen", "127.0.0.1:0", "--cert", cert, "--key", key,
                                       "--qr", qr, file], capture_output=True, timeout=5)
            assert existing.returncode != 0 and not existing.stdout and qr.read_bytes() == original
            assert not list(root.glob(".device-share-qr-*"))
            try:
                check(download, 200)
            except urllib.error.URLError as exc:
                assert isinstance(exc.reason, ssl.SSLCertVerificationError), exc
            else:
                raise AssertionError("untrusted test cert unexpectedly accepted")
            assert check(download, 200, tls=tls)[0] == payload
            form, headers = check(upload, 200, tls=tls)
            assert b'type="file"' in form and "form-action 'self'" in headers["Content-Security-Policy"]
            assert headers["Cache-Control"] == "no-store"
            part = os.urandom(32768)
            body = (b'--fixture\r\nContent-Disposition: form-data; name="file"; '
                    b'filename="test.bin"\r\n\r\n' + part + b'\r\n--fixture--\r\n')
            headers = {"Content-Type": "multipart/form-data; boundary=fixture"}
            check(upload, 403, tls=tls, data=b"", headers={**headers, "Origin": "https://example.invalid"})
            assert not list(uploads.iterdir())
            origin = upload.split("/upload/", 1)[0]
            check(upload, 201, tls=tls, data=body, headers={**headers, "Origin": origin})
            check(upload, 410, tls=tls, data=b"", headers=headers)
            saved = list(uploads.iterdir())
            assert len(saved) == 1 and saved[0].name.endswith("-test.bin")
            assert saved[0].read_bytes() == part
        plaintext_limit = subprocess.run([cli, "share", "--download-limit", "1", file],
                                         capture_output=True, timeout=5)
        assert plaintext_limit.returncode != 0 and not plaintext_limit.stdout
        with launch(cli, "--listen", "127.0.0.1:0", "--cert", cert, "--key", key,
                    "--download-limit", "2", file) as link:
            limited = link()
            page, meta = check(limited, 200, tls=tls)
            assert b"Download attempts left: 2" in page and b"?download=1" in page
            assert "text/html" in meta["Content-Type"]
            direct = limited + "?download=1"
            check(direct, 416, tls=tls, headers={"Range": "bytes=0-15"})
            check(direct, 400, tls=tls, headers={"If-None-Match": "*"})
            check(direct, 400, tls=tls, headers={"Sec-Purpose": "prefetch"})
            dest = urlsplit(direct)
            conn = http.client.HTTPSConnection(dest.hostname, dest.port, timeout=5, context=tls)
            try:
                conn.request("HEAD", dest.path + "?" + dest.query)
                res = conn.getresponse()
                assert res.status == 200 and res.read() == b""
            finally:
                conn.close()
            assert b"Download attempts left: 2" in check(limited, 200, tls=tls)[0]

            barrier = threading.Barrier(6)
            def attempt():
                barrier.wait(timeout=5)
                conn = http.client.HTTPSConnection(dest.hostname, dest.port, timeout=5, context=tls)
                try:
                    conn.request("GET", dest.path + "?" + dest.query)
                    reply = conn.getresponse()
                    data = reply.read()
                    if reply.status == 200:
                        assert data == payload
                    else:
                        assert reply.status == 410 and payload[:256] not in data
                    return reply.status
                finally:
                    conn.close()
            with ThreadPoolExecutor(max_workers=6) as pool:
                statuses = list(pool.map(lambda _: attempt(), range(6)))
            assert sorted(statuses) == [200, 200, 410, 410, 410, 410], statuses
            closed, _ = check(limited, 410, tls=tls)
            assert b"Download unavailable" in closed and b'href="?download=1"' not in closed
        with launch(cli, "--listen", "127.0.0.1:0", "--cert", cert, "--key", key,
                    "--download-limit", "1", file) as link:
            limited = link()
            dest = urlsplit(limited)
            conn = http.client.HTTPSConnection(dest.hostname, dest.port, timeout=5, context=tls)
            try:
                conn.request("GET", dest.path + "?download=1")
                reply = conn.getresponse()
                assert reply.status == 200 and reply.read(1) == payload[:1]
                reply.close()
            finally:
                conn.close()
            check(limited + "?download=1", 410, tls=tls)
        print("PASS: limited preview, no-charge metadata/rejected requests, concurrent cap and one-use response")
        if args.browser:
            spki_pem = subprocess.check_output(["openssl", "x509", "-in", str(cert), "-pubkey", "-noout"], timeout=5)
            spki_der = subprocess.check_output(["openssl", "pkey", "-pubin", "-outform", "DER"], input=spki_pem, timeout=5)
            pin = base64.b64encode(hashlib.sha256(spki_der).digest()).decode()
            browser_sink = root / "browser-sink"
            browser_sink.mkdir()
            with launch(cli, "--listen", "127.0.0.1:0", "--cert", cert, "--key", key,
                        "--upload-dir", browser_sink, file) as link:
                link()
                upload = link()
                subprocess.run(["node", str(Path(__file__).with_name("browser_upload.js")),
                                str(args.browser.resolve()), str(root / "profile"), pin,
                                upload, str(file)], check=True, timeout=35)
                saved = list(browser_sink.iterdir())
                assert len(saved) == 1 and saved[0].read_bytes() == payload
                used, meta = check(upload, 410, tls=tls, headers={"Accept": "text/html"})
                assert b"Upload link already used" in used and b"<form" not in used
                assert "text/html" in meta["Content-Type"] and meta["Cache-Control"] == "no-store"
            print("PASS: Chromium HTTPS form saved exact bytes, showed a receipt, and closed the used link")
            downloads = root / "browser-downloads"
            downloads.mkdir()
            with launch(cli, "--listen", "127.0.0.1:0", "--cert", cert, "--key", key,
                        "--download-limit", "1", file) as link:
                limited = link()
                subprocess.run(["node", str(Path(__file__).with_name("browser_upload.js")),
                                str(args.browser.resolve()), str(root / "download-profile"), pin,
                                limited, file.name, str(downloads)], check=True, timeout=35)
                assert (downloads / file.name).read_bytes() == payload
                check(limited, 410, tls=tls)
            print("PASS: Chromium 320 px receive page downloaded exact bytes and used its single attempt")
    print("PASS: CLI loopback range download, TLS trust, exact single-use upload, and origin checks")


if __name__ == "__main__":
    main()
