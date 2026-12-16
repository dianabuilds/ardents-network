"""Disposable single-pair observation only. Emit source positions, never error text."""
import json
from pathlib import Path
import re
import sys

target = Path(sys.argv[1])
src = Path("internal/domain")
reader = (src / "endpoint/reader/reader_unix.go").resolve()
body = reader.read_text()
start = body.index("func (owner *Reader) Open(")
end = body.index("func readerCapacityRefusal", start)
segment = body[start:end].splitlines(True)
positions = [(k, "native", 0) for k in (
    "context canceled", "deadline exceeded", "timeout", "EOF", "closed",
    "connection initial", "refused", "unavailable", "permission", "reset",
    "clock", "epoch", "expired", "rejected", "invalid", "failed", "too early")]
for n, line in enumerate(segment):
    if line.lstrip().startswith("return nil,"):
        segment[n] = 'println("COLD_OPEN", ' + str(body[:start].count("\n")+1+n) + ')\n' + line
# Classify only existing fixed error descriptions from the current owners.
for name in ["endpoint", "connection", "admission", "route", "reachability", "network", "execution", "hosting"]:
    for path in sorted((src/name).rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        for number, line in enumerate(path.read_text().splitlines(), 1):
            for message in re.findall(r'errors.New\("([a-zA-Z0-9 ,./_-]{12,})"\)', line):
                positions.append((message, str(path), number))

if len(sys.argv) == 3:
    for index in map(int, sys.argv[2].split(",")):
        print(*positions[index])
    raise SystemExit

segment.insert(1, """
defer func() {
 if result != nil {
    text := result.Error()
    for i, message := range []string{""" + ",".join(json.dumps(p[0]) for p in positions) + """} {
        if strings.Contains(text,message) { println("COLD_CAUSE",i) }
    }
 }
}()
""")
modified = (body[:start] + "".join(segment) + body[end:]).replace("import (", 'import (\n"strings"', 1)
(target / "reader.go").write_text(modified)
files = {str(reader):str(target/"reader.go")}
for ident, name in enumerate(["endpoint/reader/operation_unix", "endpoint/reader/source_unix",
                              "endpoint/funding/source", "connection/reader_source",
                              "route/prefix/descriptor_exchange", "route/prefix/issuer_exchange",
                              "route/receiver/receiver_unix", "route/receiver/issuer_unix",
                              "route/receiver/bootstrap_unix", "route/issuer/exchange", "route/channel/lane", "route/channel/paid_output", "route/join/traffic_funding", "route/prefix/join_channel", "route/prefix/bootstrap_prefix"],1):
    path = (src/(name+".go")).resolve()
    lines = path.read_text().splitlines(True)
    for index, line in enumerate(lines):
        if 'return nil, errors.New("route issuer operation busy")' in line:
            lines[index] = 'println("COLD_BUSY", '+str(index+1)+')\n'+line
        if ident == 5 and index < 90: continue
        if ".err" not in line and "func(" not in line and re.match(r"^\s*return .*\berr\b", line):
            lines[index] = 'if err != nil { println("COLD_SITE", '+str(ident*10000+index+1)+') }\n'+line
    out = target / (str(ident)+".go")
    out.write_text("".join(lines))
    files[str(path)] = str(out)
for filename, before, extra in [
    ("route/bootstrap/budget.go", 'return errors.New("bootstrap output capacity unavailable")',
     'println("COLD_BURST",n,b.credit/creditScale,b.held)'),
    ("route/bootstrap/budget.go", 'return errors.New("bootstrap output lifetime unavailable")',
     'println("COLD_DEAD",1)'),
    ("endpoint/endpoint_journey_native_linux_test.go", "actual := proof.joinAccepted.Load()",
     'println("COLD_SETTLE", proof.joinAccepted.Load(),proof.joinRefilled.Load(),proof.paidSuccessors.Load())'),
]:
    path = (src/filename).resolve()
    out = target/path.name
    source = out if out.exists() else path
    text = source.read_text()
    if text.count(before)!=1: raise ValueError(filename)
    out.write_text(text.replace(before,extra+"\n"+before))
    files[str(path)] = str(out)
path = (src/"connection/stream_replacement.go").resolve()
out = target/path.name
out.write_text(path.read_text().replace("import (", 'import (\n"strings"',1).replace("records.recoveryCause = cause", """
if cause != nil {
    println("COLD_LOSS", 99999)
    for i, message := range []string{""" + ",".join(json.dumps(p[0]) for p in positions) + """} {
        if strings.Contains(cause.Error(),message) { println("COLD_LOSS",i) }
    }
}
records.recoveryCause = cause"""))
files[str(path)] = str(out)
for ident, name, key, label in [
    (11,"route/channel/lane","if _, err := l.writePayload(input[:n], buffer[:ardp.HeaderSize+n], nil); err != nil {","RELAY"),
    (3,"endpoint/funding/source","if err := flow.bootstrap(ctx, preparation, plan.Deadline, controlReceivers, false); err != nil {","COLDSTART"),
    (7,"route/receiver/receiver_unix","if err := destination.RelayFrom(source, *buffer); err != nil {","FORWARD"),
]:
    out = target/(str(ident)+".go")
    body = out.read_text()
    if body.count(key)!=1: raise ValueError(name)
    if '"strings"' not in body:
        body = body.replace("import (", 'import (\n"strings"',1)
    out.write_text(body.replace(key,key+"""
    for i, message := range []string{""" + ",".join(json.dumps(p[0]) for p in positions) + """} {
        if strings.Contains(err.Error(),message) { println("COLD_"""+label+"""",i) }
    }
"""))
path = (src/"route/channel/physical_output.go").resolve()
out = target/path.name
# Probe only. Scope the credit comparison to disposable guest binaries.
candidate = path.read_text()
for old, new in [('\tif funded {\n\t\tif _, err := fundingState(funding, false); err != nil {\n\t\t\ts.mu.Unlock()\n\t\t\treturn err\n\t\t}\n\t\treserve := uint64(paidControlReserve)\n\t\tif f.Kind == ardp.KindCredit {\n\t\t\treserve = 0\n\t\t}\n\t\t', '\tvar reserve uint64\n\tif funded {\n\t\tif _, err := fundingState(funding, false); err != nil {\n\t\t\ts.mu.Unlock()\n\t\t\treturn err\n\t\t}\n\t\treserve = paidControlReserve\n\t\tif f.Kind == ardp.KindCredit {\n\t\t\t// A CREDIT can reopen the entire negotiated receive window.\n\t\t\t// Check room for returning traffic without spending it early.\n\t\t\treserve += uint64(l.receiveWindow)\n\t\t}\n\t\t'), ('if funded && lowerPaid != nil {\n\t\treserve := uint64(paidControlReserve)\n\t\tif f.Kind == ardp.KindCredit {\n\t\t\treserve = 0\n\t\t}\n', 'if funded && lowerPaid != nil {\n\t\tif f.Kind == ardp.KindCredit {\n\t\t\t// The shared forwarding path may also have a full window\n\t\t\t// in flight. Its control traffic must still make progress.\n\t\t\treserve += uint64(ardp.ForwardingWindow)\n\t\t}\n')]:
    if candidate.count(old) != 1:
        raise ValueError("unexpected frame implementation")
    candidate = candidate.replace(old,new)
out.write_text(candidate.replace("if charge > available {", 'if charge > available {\nprintln("COLD_LIMIT", charge,available,uint64(f.Kind))').replace("if err := s.yieldBootstrapLocked", 'println("COLD_WAIT",cost,uint64(delay.Until.Sub(time.Now()).Milliseconds()),uint64(time.Until(end).Milliseconds()))\nif err := s.yieldBootstrapLocked'))
files[str(path)] = str(out)
(target / "probe.json").write_text(json.dumps({"Replace":files}))
