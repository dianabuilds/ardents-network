"""Run the real owners without editing their packages."""
import json
from pathlib import Path
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
PACKAGES = {
    'stock': 'admission/stock',
    'signer': 'admission/authorization',
    'allowance': 'admission/receiving',
    'threshold': 'route/prefix',
    'queue': 'route/channel',
}
with tempfile.TemporaryDirectory() as temp:
    overlay = Path(temp) / 'overlay.json'
    replace = {str(ROOT / 'internal/domain' / pkg / 'funding_probe_test.go'):
               str(HERE / (name + '_test.go.in')) for name, pkg in PACKAGES.items()}
    overlay.write_text(json.dumps({'Replace': replace}))
    packages = [*PACKAGES.values(), 'admission/quota',
                'admission/spending', 'endpoint/funding']
    tests = ('FundingThreshold|FundingBurn|FundingSigner|FundingAllowance|FundingControlHeadroom|FundingQueue|PaidControlRefill|'
             'EndpointRefillRetainsOriginalUntilJoined|ShortGrantQuotaAcrossCohortsAndReopen|'
             'PresentationCancellationAfterDurableMark|HolderRetryRevocationAndSingleCompletion|'
             'PermissionIssuancePresentationAndDurableSpend|ReceivingAuthorityFailureAfterSpendRetainsBurnAndReleasesCapacity|'
             'SpendPruningNeverRevivesEarlierWindow')
    cmd = ['go', 'test', '-race', '-count=1', '-v', '-overlay=' + str(overlay),
           '-run', '^Test(' + tests + ')$', *['./internal/domain/' + p for p in packages]]
    result = subprocess.run(cmd, cwd=ROOT, stdout=subprocess.PIPE, text=True)
    print(result.stdout)
    result.check_returncode()
    for name in tests.split('|'):
        if '--- PASS: Test' + name + ' (' not in result.stdout:
            raise SystemExit('missing test ' + name)
