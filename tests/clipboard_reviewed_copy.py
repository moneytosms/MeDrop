#!/usr/bin/env python3
"""Paired, PTY-driven checked clipboard copy; a private writer replaces OS access."""
import argparse, errno, contextlib, fcntl, json, os, pty, select, signal, socket, struct, subprocess, tempfile, termios, time, sys
from pathlib import Path
parser=argparse.ArgumentParser(description="Verify reviewed clipboard copy without an actual OS clipboard.")
parser.add_argument("--cli",type=Path,required=True)
parser.add_argument("--daemon",type=Path,required=True)
parser.add_argument("--require-writer",action="store_true",help="fail if the private Unix socket fixture cannot be created")
args=parser.parse_args()
cli=args.cli.resolve()
daemon=args.daemon.resolve()
payload=b"<b>private synthetic copied markup</b>\x1b[33;98m"
with tempfile.TemporaryDirectory(prefix="checked-copy-pty-") as tmp:
    root=Path(tmp); a,b=root/"sender",root/"receiver"; writer=root/"bin"; writer.mkdir()
    ledger=root/"literal.bin"
    # Only this private, synthetic socket and executable are visible to the
    # isolated CLI child. No physical clipboard/compositor is contacted.
    sock=None
    try:
        sock=socket.socket(socket.AF_UNIX)
        sock.bind(str(root/"wayland-synthetic"))
    except PermissionError as exc:
        if exc.errno not in (errno.EPERM,errno.EACCES) or args.require_writer:
            raise
        if sock is not None:
            sock.close()
        sock=None
        print("SKIP: synthetic local writer success path; private AF_UNIX unavailable")
    shim=writer/"wl-copy"
    shim.write_text(f"#!{sys.executable}\nimport sys\nfrom pathlib import Path\nassert sys.argv[1:]==['--type','text/plain;charset=utf-8']\nwith Path({str(ledger)!r}).open('ab') as f: f.write(sys.stdin.buffer.read())\n")
    shim.chmod(0o700)
    processes=[]; children=set(); fd=pid=None
    def start(state,name):
        processes.append(subprocess.Popen([daemon,"--state",state,"--listen","127.0.0.1:0","--name",name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL))
    def cmd(state,*args):
        return subprocess.check_output([cli,"--state",state,*args],timeout=7,stderr=subprocess.STDOUT)
    def await_state(state):
        until=time.monotonic()+10
        while time.monotonic()<until:
            try:return json.loads(cmd(state,"status"))
            except (subprocess.CalledProcessError,FileNotFoundError):time.sleep(.05)
        raise AssertionError("daemon did not respond")
    def offer(data=payload):
        subprocess.run([cli,"--state",a,"--json","clip","offer","receiver","-"],input=data,capture_output=True,check=True,timeout=8)
    def pending(expected):
        assert json.loads(cmd(b,"--json","receive","pending","sender"))=={"state":expected}
    def unchanged(count=0):
        assert (ledger.read_bytes() if ledger.exists() else b"")==payload*count
        assert json.loads(cmd(b,"queue"))==[]
    def screen(text):
        until=time.monotonic()+8;buf=bytearray()
        while time.monotonic()<until:
            if not select.select([fd],[],[],.1)[0]:continue
            try:buf.extend(os.read(fd,8192))
            except OSError:break
            for q,ans in ((b"\x1b]11;?\x1b\\",b"\x1b]11;rgb:0000/0000/0000\x1b\\"),(b"\x1b[6n",b"\x1b[1;1R")):
                if q in buf and q not in answered:answered.add(q);os.write(fd,ans)
            assert b"private synthetic copied markup" not in buf and b"\x1b[33;98m" not in buf
            if text.encode() in buf:return bytes(buf)
        raise AssertionError((text,bytes(buf)[-1500:]))
    def open_child(*args,available=True):
        global pid,fd,answered
        answered=set()
        pid,fd=pty.fork()
        if pid==0:
            fcntl.ioctl(0,termios.TIOCSWINSZ,struct.pack("HHHH",32,120,0,0))
            os.environ.update(TERM="xterm",NO_COLOR="1",WAYLAND_DISPLAY=str(root/("wayland-synthetic" if available else "missing-socket")),PATH=str(writer))
            os.environ.pop("WAYLAND_SOCKET",None)
            os.execv(cli,[str(cli),"--state",str(b),*args])
        children.add(pid)
    def reap(expect=0):
        global fd
        until=time.monotonic()+12;ended=0;tail=b""
        while time.monotonic()<until:
            ended,rc=os.waitpid(pid,os.WNOHANG)
            if ended: break
            if select.select([fd],[],[],.1)[0]:
                try:
                    data=tail+os.read(fd,8192)
                    assert b"private synthetic copied markup" not in data
                    tail=data[-len(payload):]
                except OSError:pass
        assert ended,"child did not exit"
        children.discard(pid);os.close(fd);fd=None
        assert (os.waitstatus_to_exitcode(rc)==0)==(expect==0)
    def send(s):os.write(fd,s)
    try:
        start(a,"sender");start(b,"receiver")
        ai,bi=await_state(a),await_state(b)
        cmd(a,"pair","receiver",bi["address"],bi["fingerprint"])
        cmd(b,"pair","sender",ai["address"],ai["fingerprint"])
        offer()
        # Actual CLI bracketed paste mode must be on; pasted y is inert.
        open_child("receive","accept-pending","sender","--copy",available=False)
        view=screen("Enter, n, or Esc cancels.")
        assert ai["fingerprint"].encode() in view
        assert b"\x1b[?2004h" in view,"bracketed paste was not enabled"
        send(b"\x1b[200~y\x1b[201~");time.sleep(.2);pending("pending");unchanged()
        send(b"n");reap();pending("pending");unchanged()
        open_child("receive","accept-pending","sender","--copy",available=False)
        screen("Enter, n, or Esc cancels.");send(b"y");reap(expect=1);pending("pending");unchanged()
        open_child("tui",available=False);screen("A Advanced");send(b"A");screen("Overview")
        send(b"O");initial=screen('Paired device: "sender"')
        send(b"\r");shown=screen("Enter Check now")
        assert ai["fingerprint"].encode() in initial+shown
        send(b"\r");screen("Review Copy text")
        send(b"c");screen("Replaces the local OS clipboard.")
        send(b"\x1b[200~y\x1b[201~");time.sleep(.2);pending("pending");unchanged()
        send(b"y");screen("No offer was pulled.");pending("pending");unchanged()
        send(b"\x1b");screen("Overview")
        send(b"\x03");reap()
        print("verified: paired CLI and TUI pasted approval is inert; unavailable writer does not consume")
        if sock is not None:
            # Stale and successful exact copy through real CLI and fixed synthetic writer.
            open_child("receive","accept-pending","sender","--copy")
            screen("Enter, n, or Esc cancels.");offer();send(b"y");reap(expect=1);pending("pending");unchanged()
            open_child("receive","accept-pending","sender","--copy")
            screen("Enter, n, or Esc cancels.");send(b"y");reap();pending("unavailable");unchanged(1)
            offer();open_child("tui");screen("A Advanced");send(b"A");screen("Overview")
            def review():
                send(b"O");initial=screen('Paired device: "sender"')
                send(b"\r");shown=screen("Enter Check now")
                assert ai["fingerprint"].encode() in initial+shown
                send(b"\r");screen("Review Copy text")
                send(b"c");screen("Replaces the local OS clipboard.")
            review();send(b"n");screen("Review Copy text");pending("pending");unchanged(1)
            send(b"c");screen("Replaces the local OS clipboard.");offer();send(b"y");screen("Acceptance was not confirmed.");pending("pending");unchanged(1)
            send(b"\x1b");screen("Overview")
            review();send(b"y");screen("Clipboard writer accepted checked text.");pending("unavailable");unchanged(2)
            print("verified: paired CLI/TUI exact checked copy, stale offer preserved, literal stdin to synthetic writer")
    finally:
        for child in children:
            with contextlib.suppress(ProcessLookupError):os.kill(child,signal.SIGKILL)
            with contextlib.suppress(ChildProcessError):os.waitpid(child,0)
        if fd is not None:
            with contextlib.suppress(OSError): os.close(fd)
        for p in processes:p.terminate()
        for p in processes:p.wait(timeout=5)
        if sock is not None: sock.close()
