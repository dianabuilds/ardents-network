"""Disposable command output measurement on an isolated CI runner. Python 3 + Go."""
from concurrent.futures import ThreadPoolExecutor
import contextlib, ctypes, json, os, subprocess, sys, tempfile, threading, time
from pathlib import Path

WIN = os.name == "nt"
N = int(os.environ.get("OUTPUT_PAIRS", "24"))
CLI = ["ardents-next", "ardents-custody"]
SUFFIX = ".exe" if WIN else ""
EVENT = b'{"schema":"ardents-source-event-v1","kind":"source-ready","at":"2026-09-25T12:30:00Z"}' + b'\n'
ROW = b'2026-09-25T12:30:00Z\tevent\tsource\t-\t-\t-\tsource-ready\t-\t""\n'
DATA = {n:b"x"*n for n in [58,1024,4<<20]}
ROOT = Path("internal/host/commandoutput")
if WIN:
    from ctypes import wintypes
    kernel = ctypes.WinDLL('kernel32',use_last_error=True)
    class Counters(ctypes.Structure):
        _fields_=[("cb",wintypes.DWORD),("faults",wintypes.DWORD),("peak",ctypes.c_size_t),("other",ctypes.c_size_t*7)]
    def usage(proc):
        h=wintypes.HANDLE(int(proc._handle))
        ts=[ctypes.c_ulonglong() for _ in range(4)]
        if not kernel.GetProcessTimes(h,*[ctypes.byref(t) for t in ts]):
            raise ctypes.WinError(ctypes.get_last_error())
        mem=Counters()
        mem.cb=ctypes.sizeof(mem)
        if not kernel.K32GetProcessMemoryInfo(h,ctypes.byref(mem),mem.cb) or mem.peak==0:
            raise RuntimeError("Windows peak working set unavailable")
        cycles=ctypes.c_ulonglong()
        if not kernel.QueryProcessCycleTime(h,ctypes.byref(cycles)):
            raise ctypes.WinError(ctypes.get_last_error())
        return (ts[2].value+ts[3].value)/10000,mem.peak/1024,cycles.value

def build(d,mode):
    out=d/mode
    out.mkdir()
    files={}
    def replace(path,old,new):
        path=path.resolve()
        text=path.read_text()
        assert text.count(old)==1,(path,old)
        target=out/(path.parent.name+'-'+path.name)
        target.write_text(text.replace(old,new))
        files[str(path)]=str(target)
    if mode=="B":
        for suffix in ["unix","windows"]:
            replace(ROOT/("process_"+suffix+".go"),'Env:   []string{}','Env:   []string{"GOMAXPROCS=1"}')
        replace(Path("tests/e2e/service/command_output_test.go"),'cmd.Env = []string{}','cmd.Env = []string{"GOMAXPROCS=1"}')
        replace(ROOT/"writer_native_test.go","func TestMain(m *testing.M) {",'''func TestMain(m *testing.M) {
            if len(os.Args)>1 && (os.Args[1]=="--test-output-peer" || os.Args[1]==outputProcessArg) {
                if os.Getenv("OUTPUT_PARENT_MARKER")!="" || os.Getenv("GOMAXPROCS")!="1" {syscall.Exit(91)}
            }''')
    if not WIN:
        # Runs only in the command parent. Read its own counters separately from its children.
        for cli in CLI:
            replace(Path("cmd",cli,"main.go"),"os.Exit(code)",r'''var u syscall.Rusage
            if syscall.Getrusage(syscall.RUSAGE_SELF,&u)!=nil {os.Exit(95)}
            fmt.Fprintf(os.Stderr,"\nOWN %d %d %d\n",u.Utime.Sec+u.Stime.Sec,u.Utime.Usec+u.Stime.Usec,u.Maxrss)
            os.Exit(code)''')
    overlay=out/"build.json"
    overlay.write_text(json.dumps({"Replace":files}))
    args=["-overlay",str(overlay),"-trimpath","-buildvcs=false","-ldflags=-w"]
    subprocess.run(["go","build",*args,"-o",str(out),*["./cmd/"+c for c in CLI]],check=True)
    env=dict(os.environ,OUTPUT_PARENT_MARKER="present")
    for cli in CLI:
        env["ARDENTS_E2E_PRODUCT_"+cli.upper().replace("-","_")]=str(out/(cli+SUFFIX))
    subprocess.run(["go","test","-overlay",str(overlay),"./internal/host/commandoutput","./tests/e2e/service","-run","^Test(CommandOutputHelper|CanceledPrepared.*|Output.*|CLIOutput.*|BlockingOutput.*|BorrowedPipe.*|NativeOutput.*)$","-count=1","-timeout=4m"],env=env,check=True)
    print("LIFETIME PASS",mode,flush=True)

def helper(path,size,mode,peak=False):
    data=DATA[size]
    env={} if mode=="A" else {"GOMAXPROCS":"1"}
    args=[str(path),"--internal-write-output",str(size)]
    with contextlib.ExitStack() as stack:
        def pipe():
            return [stack.enter_context(os.fdopen(fd,mode,buffering=0)) for fd,mode in zip(os.pipe(),["rb","wb"])]
        inp,feed=pipe()
        reply,status=pipe()
        reader,target=pipe()
        start=time.perf_counter_ns()
        if WIN:
            proc=subprocess.Popen(args,stdin=inp,stdout=target,stderr=status,env=env)
        else:
            actions=[(os.POSIX_SPAWN_DUP2,f.fileno(),i) for f,i in ((inp,0),(status,1),(target,3))]
            if peak:
                sample,observe=pipe()
                actions.append((os.POSIX_SPAWN_DUP2,observe.fileno(),2))
            else:
                actions.append((os.POSIX_SPAWN_CLOSE,2))
            pid=os.posix_spawn(args[0],args,env,file_actions=actions,setsid=True)
        if peak: observe.close()
        inp.close(); status.close(); target.close()
        try:
            remaining=memoryview(data)
            while remaining:
                n=feed.write(remaining)
                assert n>0
                remaining=remaining[n:]
            got=reader.read()
            encoded=reply.read()
        finally:
            if WIN:
                code=proc.wait(timeout=12)
            else:
                _,code,us=os.wait4(pid,0)
        elapsed=(time.perf_counter_ns()-start)/1e6
        assert code==0 and encoded==bytes(4) and got==data,(code,len(encoded),len(got))
        if peak:
            line=sample.read()
            assert line.startswith(b"VmHWM:") and line.endswith(b"kB")
            return int(line.split()[1])
        if WIN:
            cpu,rss,cycles=usage(proc)
        else:
            cpu=(us.ru_stime+us.ru_utime)*1e3
            rss=us.ru_maxrss/(1024 if sys.platform=="darwin" else 1)
        return [elapsed,cpu,rss]+([cycles] if WIN else [])

def parent(d,cli,mode):
    nextcli=cli==CLI[0]
    args=[str(d/mode/(cli+SUFFIX))]+(["diagnostics","timeline"] if nextcli else ["verify-record"])
    start=time.perf_counter_ns()
    with subprocess.Popen(args,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE,env={"OUTPUT_PARENT_MARKER":"present"}) as proc:
        out,err=proc.communicate(EVENT if nextcli else b"",timeout=15)
        elapsed=(time.perf_counter_ns()-start)/1e6
        if WIN:
            cpu,rss,cycles=usage(proc)
        else:
            err,sep,record=err.rpartition(b"\nOWN ")
            assert sep
            sec,usec,rss=map(int,record.split())
            cpu=sec*1000+usec/1000
            rss/=1024 if sys.platform=="darwin" else 1
        assert (proc.returncode,out)==((0,ROW) if nextcli else (2,b""))
        assert (not err) if nextcli else bool(err)
        assert err==parent.outputs.setdefault(cli,err)
        return [elapsed,cpu,rss]+([cycles] if WIN else [])
parent.outputs={}

def linux_peak(d):
    # Unlike wait4, VmHWM belongs to the executable's current address space.
    # The snapshot builds are used only for this supplementary measurement.
    out=d/"peak"
    out.mkdir()
    files={}
    for cli in CLI:
        src=Path("cmd",cli,"main.go").resolve()
        dest=out/(cli+".go")
        code=src.read_text()
        assert code.count("syscall.Exit(code)")==1
        code=code.replace('import (','import (\n"bytes"').replace("syscall.Exit(code)",r"""status,err:=os.ReadFile("/proc/self/status")
            if err!=nil {syscall.Exit(96)}
            for _,line:=range bytes.Split(status,[]byte{'\n'}) {
                if bytes.HasPrefix(line,[]byte("VmHWM:")) {
                    if _,err=os.Stderr.Write(line);err!=nil {syscall.Exit(97)}
                    break
                }
            }
            syscall.Exit(code)""")
        dest.write_text(code)
        files[str(src)]=str(dest)
    overlay=out/"overlay.json"
    overlay.write_text(json.dumps({"Replace":files}))
    subprocess.run(["go","build","-overlay",str(overlay),"-trimpath","-buildvcs=false","-ldflags=-w","-o",str(out),*["./cmd/"+c for c in CLI]],check=True)
    for phase in ("AA","AB"):
        for cli in CLI:
            for size in DATA:
                samples=[[],[]]
                for i in range(-2,N):
                    for index in ([0,1] if i%2==0 else [1,0]):
                        peak=helper(out/cli,size,phase[index],True)
                        if i>=0: samples[index].append(peak)
                print("OUTPUT_PEAK",json.dumps([phase,cli,size,samples],separators=(",",":")),flush=True)

def run(d):
    print("PROFILE",sys.platform,"pairs",N,"clock",time.get_clock_info("perf_counter"),flush=True)
    ordinary=d/"ordinary"
    ordinary.mkdir()
    subprocess.run(["go","build","-trimpath","-buildvcs=false","-ldflags=-w","-o",str(ordinary),*["./cmd/"+c for c in CLI]],check=True)
    for mode in ("A","B"): build(d,mode)
    with ThreadPoolExecutor(max_workers=3) as pool:
        for phase in ("AA","AB"):
            for cli in CLI:
                # Both helper arms use the same executable, only the explicit child env differs.
                path=ordinary/(cli+SUFFIX)
                for size,width in [(58,1),(1024,1),(4<<20,1),(58,3),(0,1)]:
                    samples=[[],[]]
                    for i in range(-2,N):
                        for index in ([0,1] if i%2==0 else [1,0]):
                            mode=phase[index]
                            if not size:
                                batch=[parent(d,cli,mode)]
                            elif width==1:
                                batch=[helper(path,size,mode)]
                            else:
                                ready=threading.Barrier(width)
                                def one(_):
                                    ready.wait(timeout=5)
                                    return helper(path,size,mode)
                                batch=list(pool.map(one,range(width)))
                            if i>=0: samples[index].extend([[round(x,4) for x in row] for row in batch])
                    print("OUTPUT_SAMPLE",json.dumps([phase,cli,size,width,samples],separators=(",",":")),flush=True)
            print("PHASE COMPLETE",phase,flush=True)

    if sys.platform=="linux": linux_peak(d)

if __name__=="__main__":
    # Outer timeout also covers a stuck stdin, output reader or status pipe.
    if len(sys.argv)==1:
        with tempfile.TemporaryDirectory() as tmp:
            subprocess.run([sys.executable,__file__,tmp],check=True,timeout=900)
    else:
        run(Path(sys.argv[1]).resolve())
