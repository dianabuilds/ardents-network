"""Run two active local carriers and sample the independent whole interface."""
from pathlib import Path
import json
import os
import subprocess
import sys
import tempfile

here = Path(__file__).resolve().parent
root = Path(sys.argv[1]).resolve()
if subprocess.check_output(['git','status','--porcelain'],cwd=root):
    raise SystemExit('expected clean product checkout')
print(subprocess.check_output(['git','rev-parse','HEAD'],cwd=root,text=True).strip(),flush=True)


def build(temp, name, pkg, source):
    target = temp/name
    test = temp/(name+'_test.go')
    test.write_text(source)
    overlay = temp/(name+'.json')
    path = root/'internal/domain'/pkg/'meter_probe_test.go'
    overlay.write_text(json.dumps({'Replace': {str(path): str(test)}}))
    subprocess.run(['go','test','-c','-overlay='+str(overlay),'-o',str(target),
                    './internal/domain/'+pkg],cwd=root,check=True)
    return str(target)


def sample(observer):
    out = subprocess.check_output([observer,'-test.run=^TestMeterObservation$'],text=True)
    line, = [line for line in out.splitlines() if line.startswith('sample ')]
    return tuple(map(int,line.split()[1:]))


with tempfile.TemporaryDirectory() as tmp:
    temp = Path(tmp)
    observer = build(temp,'observer','hosting/counters',(here/'observe_test.go.in').read_text())
    for name in ('tls','quic'):
        tls = name == 'tls'
        src = (here/'traffic_test.go.in').read_text().replace('PACKAGE','tls_test' if tls else 'quic')
        src = src.replace('CERT','roleCertificate' if tls else 'transportCertificate')
        src = src.replace('PROFILE','ClosedCarrierTCP' if tls else 'ClosedCarrierQUIC')
        src = src.replace('// IMPORT','roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"' if tls else '')
        src = src.replace('adapter.','roletls.' if tls else '')
        binary = build(temp,name,'route/transport/'+name,src)
        if sys.argv[2:] == ['custody']:
            test = (here / 'custody_test.go.in').read_text()
            host = build(temp, 'custody', 'hosting', test)
            result = subprocess.run([host, '-test.run=^TestLiveUnattributed$', '-test.v',
                                     '-test.timeout=90s'], env=dict(os.environ, R179_CARRIER=binary),
                                    stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            print(name, result.stdout, flush=True)
            result.check_returncode()
            if '--- PASS: TestLiveUnattributed (' not in result.stdout:
                raise SystemExit('missing live case')
            continue
        with subprocess.Popen([binary,'-test.run=^TestMeterTraffic$','-test.timeout=75s'],
                              stdin=subprocess.PIPE,stdout=subprocess.PIPE) as p:
            try:
                for phase in ('ready','0','1','0'):
                    line = p.stdout.readline().decode().strip()
                    if line != 'phase '+phase:
                        raise RuntimeError(line)
                    current = sample(observer)
                    if phase != 'ready':
                        delta = tuple(x-y for x,y in zip(current,previous))
                        print(name, 'sender',phase, 'payload',32<<20, 'interface tx rx', *delta,flush=True)
                        if min(delta) < 32<<20:
                            raise RuntimeError('whole loopback increment below delivered payload')
                    previous = current
                    p.stdin.write(b'\x01')
                    p.stdin.flush()
                if p.wait(timeout=15):
                    raise RuntimeError(p.stdout.read().decode())
            finally:
                if p.poll() is None:
                    p.kill()
