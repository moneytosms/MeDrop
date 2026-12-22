import json,os,subprocess,tempfile,time,pathlib,pexpect,sys
bins=pathlib.Path(sys.argv[1] if len(sys.argv)>1 else os.environ.get("RC_VERIFY_BIN",str(pathlib.Path(__file__).with_name("verify-bin")))).resolve()
env=dict(os.environ,DEVICE_SHARE_IDENTITY_BACKEND="file",TERM="xterm-256color")
with tempfile.TemporaryDirectory(prefix="incoming-approval-") as tmp:
 p=pathlib.Path(tmp)
 procs=[]
 def cli(d,*args,raw=False):
  proc=subprocess.run([str(bins/"share"),"--state",str(d),"--json",*args],env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True,timeout=10,check=True)
  return proc.stdout if raw else json.loads(proc.stdout)
 def wait(f,t=20):
  end=time.monotonic()+t
  while time.monotonic()<end:
   try:
    r=f()
    if r:return r
   except (subprocess.CalledProcessError,json.JSONDecodeError):pass
   time.sleep(.1)
  raise RuntimeError("timeout")
 try:
  a,b=p/"a",p/"b"
  for state,name in [(a,"A"),(b,"B")]:
   procs.append(subprocess.Popen([str(bins/"shared"),"--state",str(state),"--name",name,"--listen","127.0.0.1:0"],env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL))
  ast=wait(lambda:cli(a,"status"));bst=wait(lambda:cli(b,"status"))
  cli(a,"pair","B",bst["address"],bst["fingerprint"])
  cli(b,"pair","A",ast["address"],ast["fingerprint"])
  cfg=cli(b,"config","set","receiving.require_approval=true")
  assert cfg["receiving"]["require_approval"] is True
  src=p/"source.txt";data=b"exact original literal bytes\n";src.write_bytes(data)
  cli(a,"send","B",str(src))
  notices=wait(lambda:cli(b,"receive","incoming","list"))
  assert len(notices)==1 and notices[0]["fingerprint"]==ast["fingerprint"] and notices[0]["state"]=="pending"
  assert cli(b,"inbox")==[] and not list((b/".partial").iterdir())
  n=notices[0]
  ch=pexpect.spawn(str(bins/"share"),["--state",str(b),"tui"],env=env,encoding="utf-8",dimensions=(80,120),timeout=15)
  ch.expect("N Native incoming requests");ch.send("N");ch.expect("a Review approval");ch.send("a");ch.expect("Confirm exact decision")
  # Do not interpret pasted y as approval.
  ch.send("\x1b[200~y\x1b[201~")
  time.sleep(.25)
  assert cli(b,"receive","incoming","list")[0]["state"]=="pending"
  ch.send("y");ch.expect("Incoming decision confirmed")
  ch.send("\x1b");ch.expect("N Native incoming requests");ch.send("x");ch.expect(pexpect.EOF);ch.close();assert ch.exitstatus==0
  items=wait(lambda:cli(b,"inbox"),20)
  assert len(items)==1 and (b/items[0]["path"]).read_bytes()==data
  assert cli(b,"receive","incoming","list")==[]
  print("PASS: paired real TUI native incoming metadata-only, literal reviewed approval, byte exact delivery")
 finally:
  for proc in procs:
   proc.terminate()
  for proc in procs:
   try:proc.wait(timeout=5)
   except subprocess.TimeoutExpired:proc.kill();proc.wait()
