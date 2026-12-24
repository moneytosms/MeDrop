import contextlib, fcntl, json, os, pty, select, signal, struct, subprocess, tempfile, termios, time
from pathlib import Path

tool=Path(os.environ.get("RC_VERIFY_BIN",str(Path(__file__).resolve().with_name("verify-bin")))).resolve()
with tempfile.TemporaryDirectory(prefix="inbox-forward-pty-") as tmp:
    root=Path(tmp).resolve()
    a,b=root/"sender",root/"recipient"
    processes=[]; children=set(); fd=pid=None
    def start(state,name):
        p=subprocess.Popen([tool/"shared","--state",state,"--listen","127.0.0.1:0","--name",name],
                         stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        processes.append(p)
        return p
    def cmd(state,*args,check=True):
        return subprocess.run([tool/"share","--state",state,*args],timeout=6,check=check,
                               stdout=subprocess.PIPE,stderr=subprocess.PIPE)
    def await_state(state):
        until=time.monotonic()+10
        while time.monotonic()<until:
            p=cmd(state,"status",check=False)
            if p.returncode==0:return json.loads(p.stdout)
            time.sleep(.1)
        raise AssertionError("daemon not ready")
    def inbox():
        return json.loads(cmd(b,"--json","inbox").stdout)
    def wait_child(child,timeout=5):
        until=time.monotonic()+timeout
        while time.monotonic()<until:
            ended,rc=os.waitpid(child,os.WNOHANG)
            if ended:return ended,rc
            time.sleep(.05)
        raise AssertionError("terminal did not exit in time")
    def screen(word):
        end=time.monotonic()+12;out=bytearray()
        while time.monotonic()<end:
            if not select.select([fd],[],[],.15)[0]:continue
            try:out.extend(os.read(fd,8192))
            except OSError:break
            for q,ans in ((b"\x1b]11;?\x1b\\",b"\x1b]11;rgb:0000/0000/0000\x1b\\"),(b"\x1b[6n",b"\x1b[1;1R")):
                if q in out and q not in answered:answered.add(q);os.write(fd,ans)
            if word.encode() in out:return bytes(out)
        raise AssertionError(f"missing {word!r}: {out[-1500:]!r}")
    try:
        start(a,"sender"); recipient=start(b,"recipient")
        ai,bi=await_state(a),await_state(b)
        cmd(a,"pair","recipient",bi["address"],bi["fingerprint"])
        cmd(b,"pair","sender",ai["address"],ai["fingerprint"])
        path=root/"sample.txt";data=b"exact saved bytes remain\n";path.write_bytes(data)
        for _ in range(2):cmd(a,"send","recipient",str(path))
        until=time.monotonic()+12
        while len(items:=inbox())!=2:
            assert time.monotonic()<until
            time.sleep(.05)
        first, second=items
        cli_args=("inbox","forward",first["transfer_key"],"--digest",first["digest"],"--peer","sender","--fingerprint",ai["fingerprint"])
        assert cmd(b,*cli_args,check=False).returncode!=0
        assert len(inbox())==2
        confirmation=cmd(b,"--json",*cli_args,"--yes")
        assert len(json.loads(confirmation.stdout)["transfer_id"])==64
        def dest_inbox():
            return json.loads(cmd(a,"--json","inbox").stdout)
        until=time.monotonic()+12
        while len(dest_inbox())!=1:
            assert time.monotonic()<until
            time.sleep(.05)
        assert inbox()==items
        answered=set()
        pid,fd=pty.fork()
        if pid==0:
            fcntl.ioctl(0,termios.TIOCSWINSZ,struct.pack("HHHH",42,160,0,0))
            os.environ.update(TERM="xterm",NO_COLOR="1")
            os.execv(tool/"share",[str(tool/"share"),"--state",str(b),"tui"])
        children.add(pid)
        screen("A Advanced")
        os.write(fd,b"A")
        screen("Overview")
        os.write(fd,b"i");screen('> "sample.txt')
        os.write(fd,b"f");screen('> "sender"')
        os.write(fd,b"\r");review=screen("y Queue forward")
        assert second["transfer_key"].encode() in review and second["digest"].encode() in review
        assert ai["fingerprint"].encode() in review
        os.write(fd,b"\x1b[200~y\x1b[201~");time.sleep(.2)
        assert len(dest_inbox())==1 and len(inbox())==2
        os.write(fd,b"n");screen('> "sample.txt')
        assert len(dest_inbox())==1 and len(inbox())==2
        os.write(fd,b"f");screen('> "sender"')
        os.write(fd,b"\r");screen("y Queue forward")
        os.write(fd,b"y");screen("Forward queued:")
        until=time.monotonic()+12
        while len(dest_inbox())!=2:
            assert time.monotonic()<until
            time.sleep(.05)
        assert inbox()==items
        os.write(fd,b"\x03");ended,rc=wait_child(pid);children.discard(ended);os.close(fd);fd=None
        assert os.waitstatus_to_exitcode(rc)==0
        for row in items:assert (b/row["path"]).read_bytes()==data
        for row in dest_inbox():assert (a/row["path"]).read_bytes()==data
        print("VERIFIED_CLI_TUI_FORWARD_PINNED_MANAGED_RECEIPTS_EXACT_BYTES_ORIGINAL_RETAINED")
    finally:
        for child in children:
            with contextlib.suppress(ProcessLookupError):os.kill(child,signal.SIGTERM)
            with contextlib.suppress(ChildProcessError,ProcessLookupError):
                os.kill(child,signal.SIGKILL);os.waitpid(child,0)
        for p in processes:p.terminate()
        for p in processes:p.wait(timeout=5)
