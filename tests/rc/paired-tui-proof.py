import contextlib, errno, fcntl, json, os, pty, select, signal, struct, subprocess, tempfile, termios, time, urllib.parse, zlib
from pathlib import Path

BIN=Path(os.environ.get('RC_VERIFY_BIN',str(Path(__file__).with_name('verify-bin')))).resolve()
CLI=BIN/'share'; DAEMON=BIN/'shared'

def png_bytes():
    def chunk(typ,data):
        return struct.pack('!I',len(data))+typ+data+struct.pack('!I',zlib.crc32(typ+data)&0xffffffff)
    raw=b''.join(b'\0'+bytes([11,22,33,255])*2 for _ in range(3))
    return b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('!IIBBBBB',2,3,8,6,0,0,0))+chunk(b'IDAT',zlib.compress(raw))+chunk(b'IEND',b'')

def cmd(state,*args):
    return subprocess.check_output([CLI,'--state',state,'--json',*map(str,args)],timeout=12,stderr=subprocess.STDOUT)
def get(state,*args):return json.loads(cmd(state,*args))
def eventually(fn,timeout=20):
    end=time.monotonic()+timeout
    while time.monotonic()<end:
        try:
            v=fn()
            if v:return v
        except (subprocess.CalledProcessError,FileNotFoundError,ValueError):pass
        time.sleep(.15)
    raise AssertionError('condition not met')

class Terminal:
    def __init__(self,state):
        pid,fd=pty.fork()
        if pid==0:
            fcntl.ioctl(0,termios.TIOCSWINSZ,struct.pack('HHHH',44,132,0,0))
            os.environ.update(TERM='xterm',NO_COLOR='1')
            os.execv(CLI,[str(CLI),'--state',str(state),'tui'])
        self.pid,self.fd=pid,fd;self.answered=set();self.last=b''
    def send(self,s):os.write(self.fd,s.encode() if isinstance(s,str) else s)
    def paste(self,s):self.send(b'\x1b[200~'+s.encode()+b'\x1b[201~')
    def pump(self,timeout=.15):
        if not select.select([self.fd],[],[],timeout)[0]:return b''
        data=os.read(self.fd,16384)
        if not data:raise AssertionError('terminal closed')
        self.last=(self.last+data)[-65536:]
        for q,reply in ((b'\x1b]11;?\x1b\\',b'\x1b]11;rgb:0000/0000/0000\x1b\\'),(b'\x1b[6n',b'\x1b[1;1R')):
            if q in self.last and q not in self.answered:self.answered.add(q);self.send(reply)
        return data
    def expect(self,word,timeout=15):
        data=b'';end=time.monotonic()+timeout;word=word.encode() if isinstance(word,str) else word
        while time.monotonic()<end:
            data+=self.pump()
            if word in data:return data
        raise AssertionError(f'missing {word!r}, output tail {data[-1600:]!r}, prior {self.last[-2000:]!r}')
    def settle(self):
        end=time.monotonic()+.4
        while time.monotonic()<end:self.pump(.08)
    def close(self):
        with contextlib.suppress(ProcessLookupError):os.kill(self.pid,signal.SIGTERM)
        # A wedged terminal must not hold the fixture or its temporary state.
        try:
            deadline=time.monotonic()+3
            while time.monotonic()<deadline:
                ended,_=os.waitpid(self.pid,os.WNOHANG)
                if ended:break
                time.sleep(.05)
            else:
                with contextlib.suppress(ProcessLookupError):os.kill(self.pid,signal.SIGKILL)
                os.waitpid(self.pid,0)
        except ChildProcessError:
            pass
        finally:
            os.close(self.fd)

def card(st):return 'deviceshare://pair?'+urllib.parse.urlencode({'v':'1','name':st['name'],'addr':st['address'],'sha256':st['fingerprint']})

with tempfile.TemporaryDirectory(prefix='tui-v1-proof-') as tmp:
    root=Path(tmp);a=root/'sender';b=root/'recipient';procs=[];ui=None
    try:
        for state,name in ((a,'sender'),(b,'recipient')):
            procs.append(subprocess.Popen([DAEMON,'--state',state,'--listen','127.0.0.1:0','--name',name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL))
        ai=eventually(lambda:get(a,'status'));bi=eventually(lambda:get(b,'status'))
        ui=Terminal(a);ui.expect('A Advanced');ui.send('A');ui.expect('Overview')
        ui.send('K');ui.expect('Paste one card URI');ui.paste(card(bi));ui.expect('bytes');ui.send('\r');review=ui.expect('manual trust review')
        assert bi['fingerprint'].encode() in review and get(a,'peers')==[]
        ui.send('\r');ui.expect('Compare the entire fingerprint');assert get(a,'peers')==[]
        ui.paste('y');ui.settle();assert get(a,'peers')==[]
        ui.send('y');eventually(lambda:get(a,'peers'));ui.expect('peers');assert len(get(a,'peers'))==1 and get(a,'peers')[0]['fingerprint']==bi['fingerprint']
        cmd(b,'pair','sender',ai['address'],ai['fingerprint'])
        ui.send('x') # x returns to home; close ends this session before the restart to avoid stale output
        ui.close();ui=None
        print('VERIFIED_TUI_V1_CARD_OFFLINE_DRAFT_SEPARATE_MANUAL_TRUST',flush=True)
        ui=Terminal(a);ui.expect('A Advanced');ui.send('A');ui.expect('Overview')
        def compose(kind,value,review_marker='y Submit'):
            ui.send('M');ui.expect('To:');ui.send('\r');ui.expect('Text message (queued)');ui.send(kind);ui.expect('Ctrl+R Review');ui.paste(value);ui.settle();ui.send(b'\x12');return ui.expect(review_marker)
        def yes(result):
            ui.paste('y');ui.settle();ui.send('y');ui.expect(result);ui.send(b'\x1b');ui.expect('Overview')
        msg='Literal café\nsecond line: <b>content</b>'
        page=compose('1',msg);assert bi['fingerprint'].encode() in page
        assert get(a,'queue')==[];ui.paste('y');ui.settle();assert get(a,'queue')==[]
        ui.send('y');ui.expect('Text message queued');ui.send(b'\x1b');ui.expect('Overview')
        row=eventually(lambda:next((v for v in get(b,'inbox') if v['kind']=='text'),None));assert get(b,'inbox','read',row['transfer_key'])['text']==msg
        print('VERIFIED_TUI_TEXT_PASTE_BLOCK_AND_EXACT_RECEIVED_BYTES',flush=True)
        html='<b>literal & café</b>\n<script>not executed</script>'
        page=compose('3',html);assert b'Replaces any earlier local clipboard offer' in page
        assert get(b,'receive','pending','sender')['state']=='unavailable';ui.paste('y');ui.settle();assert get(b,'receive','pending','sender')['state']=='unavailable'
        ui.send('y');ui.expect('Clipboard offer created');ui.send(b'\x1b');ui.expect('Overview');reply=get(b,'clip','pull','sender');assert reply['text']==html and reply['format']=='html'
        print('VERIFIED_TUI_HTML_LITERAL_ONE_TIME_OFFER',flush=True)
        page=compose('5','not-on-disk.txt\n1234');assert b'not-on-disk.txt' in page and b'1234' in page
        yes('File reference offer created');ref=get(b,'clip','pull','sender','--allow-file-ref');assert ref['file_ref']=={'name':'not-on-disk.txt','size_bytes':1234}
        print('VERIFIED_TUI_METADATA_ONLY_FILE_REFERENCE',flush=True)
        src=root/'selected.png';original=png_bytes();src.write_bytes(original)
        page=compose('6',str(src));assert b'PNG: 2 x 3 pixels' in page
        src.write_bytes(b'changed after review');yes('Frozen PNG offer created');target=root/'saved.png';get(b,'clip','pull','sender','--save-png',str(target));assert target.read_bytes()==original
        print('VERIFIED_TUI_FROZEN_PNG_EXACT_BYTES_AFTER_SOURCE_CHANGE',flush=True)
        # A loopback listener must never create a private-network pairing offer.
        ui.send('Y');ui.expect('y Start');ui.send('y');ui.expect('Start not confirmed');assert len(get(a,'peers'))==1
        ui.send(b'\x1b');ui.expect('Overview');print('VERIFIED_TUI_PRIVATE_LISTENER_FAILS_CLOSED_ON_LOOPBACK',flush=True)
        # Scope of alternate-copy proof: receiver grant and immutable bytes under a new name.
        srcdir=root/'source';dstdir=root/'destination';srcdir.mkdir();dstdir.mkdir();(srcdir/'original.txt').write_bytes(b'new original bytes');(dstdir/'original.txt').write_bytes(b'existing destination bytes')
        cmd(b,'sync-grants','add','docs','sender',str(dstdir));ui.send('g');ui.expect('D Check one new file');ui.send('A');ui.expect('Device:');ui.send('\r');ui.expect('Grant supplied by recipient');ui.send('docs\r');ui.expect('Absolute local source folder');ui.paste(str(srcdir));ui.send('\r');ui.expect('ctrl+r New alternate copy name');ui.paste('original.txt');ui.send(b'\x12');ui.expect('New recipient basename');ui.paste('alternate.txt');ui.send('\r');page=ui.expect('y Prepare');assert b'original.txt' in page and b'alternate.txt' in page;ui.send('y');page=ui.expect('y Create');assert b'original.txt' in page and b'alternate.txt' in page
        (srcdir/'original.txt').write_bytes(b'mutated post review');ui.paste('y');ui.settle();assert not (dstdir/'alternate.txt').exists();ui.send('y');ui.expect('Recipient confirmed creation');assert (dstdir/'alternate.txt').read_bytes()==b'new original bytes' and (dstdir/'original.txt').read_bytes()==b'existing destination bytes'
        print('VERIFIED_TUI_ALTERNATE_COPY_IMMUTABLE_AND_NO_OVERWRITE',flush=True)
    finally:
        if ui:ui.close()
        for p in procs:p.terminate()
        for p in procs:
            with contextlib.suppress(subprocess.TimeoutExpired):p.wait(timeout=8)
