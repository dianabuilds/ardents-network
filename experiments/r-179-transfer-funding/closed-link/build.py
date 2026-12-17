"""Build an isolated Linux probe without changing the product module."""
from pathlib import Path
import hashlib
import json
import os
import shutil
import subprocess
import tempfile
import sys

root = Path.cwd()
here = Path(__file__).resolve().parent
if (subprocess.check_output(['git', 'rev-parse', 'HEAD'], text=True).strip()
        != '67f622c2a573dc8078936138a41ae31076e75f7b'
        or subprocess.check_output(['git', 'status', '--porcelain'])):
    raise SystemExit('expected clean 67f622c2a')
os.environ.update(GOOS='linux', GOARCH='amd64', CGO_ENABLED='0', GOTOOLCHAIN='local')
if 'go1.27.5 ' not in subprocess.check_output(['go', 'version'], text=True):
    raise SystemExit('expected Go 1.27.5')
base = Path(tempfile.mkdtemp()).resolve()
out = base / 'stand'
out.mkdir()
pkg = root / 'internal/domain/hosting'
files = {}


def patch(name, edits):
    src = pkg / name
    text = src.read_text()
    for old, new in edits:
        if text.count(old) != 1:
            raise SystemExit('unexpected product input ' + name)
        text = text.replace(old, new)
    (base / name).write_text(text)
    files[str(src)] = str(base / name)


if sys.argv[1:] == ['shadow']:
    binary, script = 'whole', 'shadow.sh'
    files[str(pkg / 'meter_probe_test.go')] = str(here / 'whole_test.go.in')
elif sys.argv[1:] == ['ledger']:
    binary, script = 'ledger', 'run.sh'
    files[str(pkg / 'transfer_probe_test.go')] = str(here / 'transfer_test.go.in')
    patch('period_storage.go', [
        ('"ardents-hosting-budget-v1"','"isolated-laboratory-only"'),
        ('state.Reserved > limit ||','state.Reserved > limit || state.InTx > state.Reserved || state.InRx > state.Reserved-state.InTx ||')
    ])
    patch('allowance.go', [
        ('type hostingState struct {','type hostingState struct {\n InTx, InRx uint64'),
        ('state.Used += cost','''if state.Policy.Directions == "tx" { total.Rx=0 }
 if state.Policy.Directions == "rx" { total.Tx=0 }
 if total.Tx>state.InTx || total.Rx>state.InRx || cost>state.Reserved {
 return errors.New("uncovered traffic in closed link")
 }
 state.InTx-=total.Tx
 state.InRx-=total.Rx
 state.Reserved-=cost
 state.Used += cost''')
    ])
else:
    raise SystemExit('select shadow or ledger')
overlay = {'Replace': files}
(base / 'overlay.json').write_text(json.dumps(overlay))
subprocess.run(['go', 'test', '-trimpath', '-buildvcs=false', '-c',
                '-overlay=' + str(base / 'overlay.json'), '-o', str(out / binary),
                './internal/domain/hosting'], check=True)
compose = Path('scripts/diagnostics/compose.yaml')
(out / compose.parent).mkdir(parents=True)
shutil.copyfile(root / compose, out / compose)
shutil.copyfile(here / script, out / 'run.sh')
(out / 'hashes').write_text(hashlib.sha256((out / binary).read_bytes()).hexdigest() + '  ' + binary + '\n')
print(out)
