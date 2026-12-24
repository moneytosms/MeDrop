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

with tempfile.TemporaryDirectory(prefix='tui-rich-integration-') as tmp:
    root=Path(tmp); a=root/'a'; b=root/'b'; c=root/'c'; procs=[]; ui=None
    def start(state,name):
        p=subprocess.Popen([DAEMON,'--state',state,'--listen','127.0.0.1:0','--name',name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        procs.append(p);return p
    try:
        pa=start(a,'A');pb=start(b,'B');ai=eventually(lambda:get(a,'status'));bi=eventually(lambda:get(b,'status'))
        cmd(a,'pair','B',bi['address'],bi['fingerprint']);cmd(b,'pair','A',ai['address'],ai['fingerprint'])
        ui=Terminal(b);ui.expect('A Advanced');ui.send('A');ui.expect('Overview')
        def receive(kind,path=None):
            ui.send('U');ui.expect('From:');ui.send('\r');ui.expect('File reference or text');ui.send(kind)
            if path is not None:
                ui.expect('Absolute new local PNG destination');ui.paste(str(path));ui.send('\r')
            page=ui.expect('y Receive once');assert ai['fingerprint'].encode() in page and b'not a checked generation' in page
        def end_receive(notice):
            ui.paste('y');ui.settle();ui.send('y');page=ui.expect(notice);ui.send(b'\x1b');ui.expect('Overview');return page
        cmd(a,'clip','offer-file-ref','B','metadata.txt','17');receive('1');page=end_receive('Received metadata only');assert b'metadata.txt' in page and b'17' in page;print('VERIFIED_COMBINED_RICH_FILE_REF_INCOMING',flush=True)
        png=root/'image.png';original=png_bytes();png.write_bytes(original);cmd(a,'clip','offer-png','B',str(png));dest=root/'existing.png';dest.write_bytes(b'keep');receive('2',dest);end_receive('Destination unavailable. No offer requested.');assert dest.read_bytes()==b'keep'
        new=root/'saved.png';receive('2',new);end_receive('Verified PNG saved without overwrite.');assert new.read_bytes()==original;print('VERIFIED_COMBINED_RICH_PNG_PREFLIGHT_NONCONSUMING_AND_EXACT_BYTES',flush=True)
        text=b'<b>literal</b>\nsecond line';subprocess.check_output([CLI,'--state',a,'--json','clip','offer','B','--format','html','-'],input=text,timeout=10,stderr=subprocess.STDOUT)
        alt=root/'text-not-saved.png';receive('2',alt);ui.send('y');page=ui.expect('Received literal text alternative');assert b'<b>literal</b>' not in page and not alt.exists();ui.send('p');ui.expect('<b>literal</b>');ui.send(b'\x1b');ui.expect('Overview');print('VERIFIED_COMBINED_RICH_TEXT_ALTERNATIVE_NOT_WRITTEN',flush=True)
        ui.send('G');ui.expect('Review favorite');ui.send('f');page=ui.expect('y Confirm');assert ai['fingerprint'].encode() in page;ui.paste('y');ui.settle();assert get(b,'peer-book')['favorites']==[];ui.send('y');ui.expect('Peer book change confirmed');assert get(b,'peer-book')['favorites']==['A'];ui.send(b'\x1b');ui.expect('Overview')
        pc=start(c,'C');ci=eventually(lambda:get(c,'status'));cmd(b,'pair','C',ci['address'],ci['fingerprint']);cmd(c,'pair','B',bi['address'],bi['fingerprint'])
        def group(name):
            ui.send('G');ui.expect('Review favorite');ui.send('g');ui.expect('New');ui.send('a');ui.expect('New group name');ui.paste(name);ui.send('\r');ui.expect('members selected');ui.send(' ');ui.send('\r');page=ui.expect('y Confirm');assert b'Expected group absent.' in page and ai['fingerprint'].encode() in page
        group('team');ui.send('y');ui.expect('Peer book change confirmed');assert get(b,'peer-book')['groups']['team']==['A'];ui.send(b'\x1b');ui.expect('Overview')
        group('stale');cmd(b,'trust','set-group','stale','C');ui.send('y');ui.expect('Change not confirmed.');assert get(b,'peer-book')['groups']['stale']==['C'];ui.send(b'\x1b');ui.expect('Overview');print('VERIFIED_COMBINED_FAVORITE_AND_GUARDED_GROUP_STALE_REJECTED',flush=True)
        pa.terminate();pa.wait(timeout=8);procs.remove(pa)
        file=root/'offline.txt';file.write_bytes(b'waiting job');job=get(b,'send','A',str(file));jobid=job['id']
        def pause():
            rows=get(b,'queue');j=next(v for v in rows if v['id']==jobid)
            if j['status']=='paused':return j
            if j['status']=='queued':
                try: return get(b,'queue','pause',jobid)
                except subprocess.CalledProcessError:return None
        eventually(pause)
        ui.send('Q');ui.expect(jobid);ui.send('e');ui.expect('Expiry: never');ui.paste('2h');ui.send('\r');page=ui.expect('y Confirm');assert jobid.encode() in page;ui.paste('y');ui.settle();assert not next(v for v in get(b,'queue') if v['id']==jobid).get('expires');ui.send('y');ui.expect('Transfer expiry confirmed');assert next(v for v in get(b,'queue') if v['id']==jobid).get('expires');ui.send(b'\x1b');ui.expect(jobid);ui.send('e');ui.expect('Expiry: never');ui.paste('never');ui.send('\r');ui.expect('y Confirm');ui.send('y');ui.expect('Waiting transfer expiry removed');assert not next(v for v in get(b,'queue') if v['id']==jobid).get('expires');print('VERIFIED_COMBINED_QUEUE_EXPIRY_EXACT_AND_CLEAR',flush=True)
    finally:
        if ui:ui.close()
        for p in procs:p.terminate()
        for p in procs:
            with contextlib.suppress(subprocess.TimeoutExpired):p.wait(timeout=8)
