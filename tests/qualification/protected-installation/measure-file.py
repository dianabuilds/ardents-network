"""Reduce private synthetic installed-file observations. Never starts a participant."""
import json
import re
import sys
from fractions import Fraction

MIB = 1 << 20
NS = 1_000_000_000
SMALL = 64 << 10
BULK = 33 * MIB


def require(ok, message):
    if not ok:
        raise ValueError(message)


def unique_fields(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, "duplicate field")
        result[key] = value
    return result


def fields(record, names):
    require(type(record) is dict and record.keys() == set(names.split()),
            "missing or unexpected fields, expected " + names)


def number(value, minimum=0):
    require(type(value) is int and minimum <= value < 1 << 63, "invalid counter or interval")
    return value


def digest(value, length=64):
    require(type(value) is str and len(value) == length and re.fullmatch("[0-9a-f]+", value),
            "invalid source or digest")
    return value


def resources(observations, roles):
    # Each role has a separate local clock. Never subtract timestamps across hosts.
    require(type(observations) is dict and observations.keys() == set(roles),
            "missing or unexpected role")
    totals = {}
    seen_cohorts = set()
    for role, samples in observations.items():
        require(type(samples) is list and len(samples) >= 3, "need start, active and settled samples")
        last_time = -1
        last_cpu = peak = 0
        for index, sample in enumerate(samples):
            fields(sample, "phase index at_ns cpu_us rss_kib cohort")
            phase = "start" if index == 0 else "settled" if index == len(samples) - 1 else "active"
            require(sample["phase"] == phase and number(sample["index"]) == index,
                    "missing or misplaced resource sample")
            at = number(sample["at_ns"])
            cpu = number(sample["cpu_us"])
            rss = number(sample["rss_kib"])
            if index == 0:
                cohort = digest(sample["cohort"])
                require(cohort not in seen_cohorts, "shared cohort across roles")
                seen_cohorts.add(cohort)
                initial_cpu, initial_rss = cpu, rss
            require(at > last_time and cpu >= last_cpu and sample["cohort"] == cohort,
                    "unordered sample, CPU reset or replaced role")
            peak = max(peak, rss)
            last_time, last_cpu = at, cpu
        require(peak > 0, "role RSS unobserved")
        if role in ("reader", "publisher"):
            require(initial_rss > 0 and rss > 0, "Endpoint disappeared")
        totals[role] = dict(cpu_s_per_mib=(last_cpu - initial_cpu) / 1_000_000 / (BULK / MIB),
                            sampled_peak_kib=peak, residual_kib=rss, initial_kib=initial_rss)
    return totals


def timing(raw, size):
    # Integer nanoseconds and payload counts from JourneyTiming, never rounded logs.
    fields(raw, "FirstByte Elapsed BytesAfterFirst LongestGap LongestGapOffset AfterLast Windows")
    first = number(raw["FirstByte"], 1)
    elapsed = number(raw["Elapsed"])
    remaining = number(raw["BytesAfterFirst"])
    windows = number(raw["Windows"])
    require(windows <= remaining // MIB and (windows > 0 or remaining < MIB),
            "inconsistent one-MiB windows")
    gap = number(raw["LongestGap"])
    offset = number(raw["LongestGapOffset"])
    tail = number(raw["AfterLast"])
    if remaining == 0:
        require(elapsed == gap == offset == 0, "inconsistent single write")
    else:
        require(0 < remaining < size and 0 < gap <= elapsed and size - remaining <= offset < size,
                "inconsistent delivery window")
    return dict(first_byte_ns=first, cli_completion_ns=first + elapsed + tail,
                last_to_exit_ns=tail, longest_gap_ns=gap, gap_offset=offset)


def rate(raw):
    require(raw["Elapsed"] > 0, "unobserved body rate")
    return Fraction(raw["BytesAfterFirst"] * NS, raw["Elapsed"] * MIB)


def p95(samples):
    # Nearest rank, independently per temperature, build, Carrier and seed.
    return {key: sorted(row[key] for row in samples)[len(samples) - len(samples) // 20 - 1]
            for key in ("cli_completion_ns", "first_byte_ns", "last_to_exit_ns")}


def collect(records, plan, build):
    fields(build, "revision artifact_sha256")
    digest(build["revision"], 40)
    digest(build["artifact_sha256"])

    def receive(phase, index=0):
        row = next(records, None)
        require(row is not None, "incomplete batch at " + phase)
        direct = phase in ("before", "after")
        extra = " exchange_ok" if direct else " outcome"
        if phase == "warm":
            extra += " since_cold_ns publication"
        if phase == "file":
            extra += " resources publication"
        fields(row, "build profile phase index bytes sha256 timing" + extra)
        require(row["build"] == build and row["profile"] == plan["profile"],
                "mixed revision, artifact or profile")
        require(row["phase"] == phase and number(row["index"]) == index,
                "missing, duplicate or out-of-order attempt at " + phase)
        small = phase in ("cold", "warm")
        size = SMALL if small else BULK
        expected = plan["small_sha256" if small else "bulk_sha256"]
        require(number(row["bytes"]) == size and row["sha256"] == expected, "payload mismatch")
        measured = timing(row["timing"], size)
        if direct:
            require(row["exchange_ok"] is True and row["timing"]["Windows"] > 0 and
                    row["timing"]["AfterLast"] == 0, "incomplete direct TCP exchange")
        else:
            require(row["timing"]["AfterLast"] > 0, "missing CLI completion timing")
            result = row["outcome"]
            fields(result, "reader_exit clean_terminals")
            require(number(result["reader_exit"]) == 0 and number(result["clean_terminals"]) == 1,
                    "unsuccessful completion")
        # Each pair keeps its publication live across both reads.
        if phase in ("warm", "file"):
            publication = row["publication"]
            fields(publication, "publish_exit joined withdrawn reserved_bytes")
            require(number(publication["publish_exit"]) == 0 and publication["joined"] is True and
                    publication["withdrawn"] is True and number(publication["reserved_bytes"]) == 0,
                    "unsuccessful publication or cleanup")
        if phase == "warm":
            require(NS <= number(row["since_cold_ns"]) <= 30 * NS, "warm interval outside 1–30 s")
        return row, measured

    cold, warm = [], []
    for index in range(plan["pairs"]):
        cold.append(receive("cold", index)[1])
        warm.append(receive("warm", index)[1])
    before = rate(receive("before")[0]["timing"])
    row, bulk = receive("file")
    body = rate(row["timing"])
    after = rate(receive("after")[0]["timing"])
    drift = max(before, after) / min(before, after) - 1
    require(drift <= Fraction(1, 10), "direct TCP drift exceeds 10%")
    bulk.update(body_mib_s=float(body), before_mib_s=float(before), after_mib_s=float(after),
                drift_percent=float(100 * drift), ratio_to_direct=float(2 * body / (before + after)),
                roles=resources(row["resources"], plan["roles"]))
    return dict(build=build, cold_p95=p95(cold), warm_p95=p95(warm), file=bulk)


def report(records):
    plan = next(records, None)
    fields(plan, "scope profile pairs roles small_sha256 bulk_sha256 baseline candidate")
    require(plan["scope"] == "synthetic", "only synthetic observations supported")
    fields(plan["profile"], "carrier manifest_sha256")
    require(plan["profile"]["carrier"] in ("ardents-carrier-tcp-tls-v2", "ardents-carrier-quic-v2"),
            "unknown Carrier")
    digest(plan["profile"]["manifest_sha256"])
    digest(plan["small_sha256"])
    digest(plan["bulk_sha256"])
    number(plan["pairs"], 1)
    roles = plan["roles"]
    require(type(roles) is list and all(type(r) is str and re.fullmatch("[a-z][a-z0-9-]{0,31}", r)
                                        for r in roles) and len(set(roles)) == len(roles)
            and {"reader", "publisher"} <= set(roles), "invalid role inventory")
    baseline = collect(records, plan, plan["baseline"])
    candidate = collect(records, plan, plan["candidate"])
    require(baseline["build"]["revision"] != candidate["build"]["revision"],
            "expected different source revisions")
    require(next(records, None) is None, "unexpected additional observation")
    return dict(scope="synthetic", profile=plan["profile"], pairs=plan["pairs"],
                baseline=baseline, candidate=candidate)


def read_records(source):
    for line in source:
        row = json.loads(line, object_pairs_hook=unique_fields)
        require(type(row) is dict, "expected one object per line")
        yield row


if __name__ == "__main__":
    try:
        print(json.dumps(report(read_records(sys.stdin)), allow_nan=False))
    except ValueError as error:
        sys.exit("refused: " + str(error))
