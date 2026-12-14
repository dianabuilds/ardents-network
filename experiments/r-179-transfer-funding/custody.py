"""Run isolated Hosting probes using the selected clean product checkout."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(sys.argv[1]).resolve()
if subprocess.check_output(['git', 'status', '--porcelain'], cwd=root):
    raise SystemExit('use a clean checkout')
print(subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=root, text=True).strip(), flush=True)
with tempfile.TemporaryDirectory() as tmp:
    test = Path(__file__).with_name('custody_test.go.in').resolve()
    dest = root / 'internal/domain/hosting/custody_probe_test.go'
    overlay = Path(tmp) / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': {str(dest): str(test)}}))
    run = subprocess.run(['go','test','-race','-count=1','-timeout=10m','-v',
                          '-overlay='+str(overlay),'-run','^TestMeter(Continuity|Long|Crash|Custody|LocalPoint)$',
                          './internal/domain/hosting'],cwd=root,stdout=subprocess.PIPE,
                         stderr=subprocess.STDOUT,text=True)
    print(run.stdout)
    run.check_returncode()
    for test in ('Continuity/deadline','Continuity/reset','Continuity/identity','Long/retained','Long/confirmed','LocalPoint/tx','LocalPoint/rx','LocalPoint/tx+rx','Custody/1','Custody/16','Custody/64','Crash/before','Crash/pending','Crash/committed'):
        if '--- PASS: TestMeter'+test+' (' not in run.stdout:
            raise SystemExit('missing test '+test)
