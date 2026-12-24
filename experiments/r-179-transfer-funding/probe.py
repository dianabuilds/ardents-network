"""Run the real owners without editing their packages."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
if len(sys.argv) > 2:
    raise SystemExit("usage: probe.py [candidate-checkout]")
candidate = len(sys.argv) == 2
if candidate:
    ROOT = Path(sys.argv[1]).resolve()
    head = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT, text=True).strip()
    if subprocess.check_output(['git', 'status', '--porcelain'], cwd=ROOT):
        raise SystemExit("candidate must be clean for source attribution")
    print(head, flush=True)
PACKAGES = {
    'stock': 'admission/stock',
    'signer': 'admission/authorization',
    'allowance': 'admission/receiving',
    'threshold': 'route/prefix',
    'queue': 'route/channel',
}
if candidate:
    PACKAGES.update(stream='connection/transfer', holds='hosting', returns='route/receiver')
with tempfile.TemporaryDirectory() as temp:
    overlay = Path(temp) / 'overlay.json'
    replace = {str(ROOT / 'internal/domain' / pkg / 'funding_probe_test.go'):
               str(HERE / (name + '_test.go.in')) for name, pkg in PACKAGES.items()}
    if candidate:
        if not __debug__:
            raise SystemExit("assertions required")
        sys.dont_write_bytecode = True
        from windows import signer_plan
        schedule = Path(temp) / 'schedule_test.go'
        schedule.write_text((HERE / 'schedule_test.go.in').read_text().replace(
            '/* requests */', ','.join('{%d,%d,%d}' % row for row in signer_plan())))
        replace[str(ROOT / 'internal/domain/admission/authorization/schedule_probe_test.go')] = str(schedule)
    overlay.write_text(json.dumps({'Replace': replace}))
    packages = [*PACKAGES.values(), 'admission/quota',
                'admission/spending', 'endpoint/funding']
    tests = ('FundingThreshold|FundingBurn|FundingSigner|FundingAllowance|FundingControlHeadroom|FundingQueue|PaidControlRefill|'
             'EndpointRefillRetainsOriginalUntilJoined|ShortGrantQuotaAcrossCohortsAndReopen|'
             'PresentationCancellationAfterDurableMark|HolderRetryRevocationAndSingleCompletion|'
             'PermissionIssuancePresentationAndDurableSpend|ReceivingAuthorityFailureAfterSpendRetainsBurnAndReleasesCapacity|'
             'SpendPruningNeverRevivesEarlierWindow')
    if candidate:
        packages.append('route/transport/tls')
        tests = ('FundingSchedule|FundingStream|ContinuousRecoveryAfterShortPublisherWrite|SendQueueBoundAppliesBackpressureButAllowsReplay|'
                 'JoinPhysicalFailuresRequireBothAcceptedCarriers|RoleTLSAuthenticatesExactPeerAndCarriesBytes|'
                 'FundingHolds|FundingReturns|RenewalChargesOnlyOutstandingControl|'
                 'ParentReplenishmentPreservesConcurrentDebits|ParentAdmitChargesCompleteFrameBeforeVerification|'
                 + tests)
    cmd = ['go', 'test', '-race', '-count=1', '-v', '-overlay=' + str(overlay),
           '-run', '^Test(' + tests + ')$', *['./internal/domain/' + p for p in packages]]
    result = subprocess.run(cmd, cwd=ROOT, stdout=subprocess.PIPE, text=True)
    print(result.stdout)
    result.check_returncode()
    for name in tests.split('|'):
        if '--- PASS: Test' + name + ' (' not in result.stdout:
            raise SystemExit('missing test ' + name)
