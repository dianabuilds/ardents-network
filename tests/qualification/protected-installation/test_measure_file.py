"""Deterministic observations for the offline file measurement check."""
import copy
import hashlib
import io
import json
from pathlib import Path
import runpy
import subprocess
import sys
import unittest

SCRIPT = Path(__file__).with_name("measure-file.py")
tool = runpy.run_path(str(SCRIPT))
SECOND = 1_000_000_000
MIB = 1 << 20


def batch():
    # Different identities, identical synthetic workload. No actual build or capture.
    plan = dict(scope="synthetic", pairs=20, roles=["reader", "publisher"],
                baseline=dict(revision="a" * 40, artifact_sha256="1" * 64),
                candidate=dict(revision="b" * 40, artifact_sha256="2" * 64),
                profile=dict(carrier="ardents-carrier-tcp-tls-v2", manifest_sha256="3" * 64),
                small_sha256=hashlib.sha256(bytes(65536)).hexdigest(),
                bulk_sha256=hashlib.sha256(bytes(33 * MIB)).hexdigest())
    yield plan
    for build in (plan["baseline"], plan["candidate"]):
        def observation(phase, size, digest, first, elapsed, remaining, tail, index=0):
            timing = dict(FirstByte=first, Elapsed=elapsed, BytesAfterFirst=remaining,
                          LongestGap=elapsed, LongestGapOffset=size - remaining if remaining else 0,
                          AfterLast=tail, Windows=int(remaining >= MIB))
            return dict(build=build, profile=plan["profile"], phase=phase, index=index,
                        bytes=size, sha256=digest, timing=timing)

        done = dict(reader_exit=0, clean_terminals=1)
        publication = dict(publish_exit=0, joined=True, withdrawn=True, reserved_bytes=0)
        for index in range(plan["pairs"]):
            # Reverse order and one high outlier. A single output write has no body rate.
            delay = (20 - index) * 1_000_000
            cold = observation("cold", 65536, plan["small_sha256"], 2 * SECOND + delay,
                               0, 0, 5_000_000, index)
            yield dict(cold, outcome=done)
            warm = observation("warm", 65536, plan["small_sha256"], delay,
                               1_000_000, 32768, 3_000_000, index)
            yield dict(warm, since_cold_ns=SECOND, outcome=done, publication=publication)
        for phase, duration in (("before", 1_100_000_000), ("file", 2 * SECOND), ("after", SECOND)):
            row = observation(phase, 33 * MIB, plan["bulk_sha256"], 17_000_000, duration,
                              32 * MIB, 7_000_000 if phase == "file" else 0)
            if phase == "file":
                row.update(outcome=done, publication=publication, resources={})
                for role, scale in (("reader", 1), ("publisher", 2)):
                    # Identical local accounting IDs on distinct fixture hosts.
                    host = "guest-a" if role == "reader" else "guest-b"
                    cohort = hashlib.sha256(f"{host}/42".encode()).hexdigest()
                    row["resources"][role] = [
                        dict(phase=("start", "active", "active", "settled")[i], index=i,
                             at_ns=i * SECOND, cpu_us=300 + i * 11_000_000 * scale,
                             rss_kib=rss * scale, cohort=cohort)
                        for i, rss in enumerate([1024, 8192, 6144, 2048])]
            else:
                row["exchange_ok"] = True
            yield row


def encode(rows):
    return "".join(json.dumps(row) + "\n" for row in rows)


def reduce_rows(rows):
    return tool["report"](tool["read_records"](io.StringIO(encode(rows))))


class FileMeasurements(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        # Independent records, just as received through stdin.
        cls.rows = list(tool["read_records"](io.StringIO(encode(batch()))))

    def test_cli(self):
        result = subprocess.run([sys.executable, "-I", "-S", str(SCRIPT)], text=True,
                                input=encode(self.rows), capture_output=True, check=True)
        summary = json.loads(result.stdout)
        self.assertEqual(summary["scope"], "synthetic")
        for build in ("baseline", "candidate"):
            data = summary[build]
            self.assertEqual(data["cold_p95"]["cli_completion_ns"], 2_024_000_000)
            self.assertEqual(data["warm_p95"]["cli_completion_ns"], 23_000_000)
            self.assertEqual(data["warm_p95"]["first_byte_ns"], 19_000_000)
            bulk = data["file"]
            self.assertEqual(bulk["drift_percent"], 10)
            self.assertEqual(bulk["body_mib_s"], 16)
            self.assertAlmostEqual(bulk["ratio_to_direct"], 11 / 21)
            self.assertEqual(bulk["longest_gap_ns"], 2 * SECOND)
            self.assertEqual(bulk["gap_offset"], MIB)
            self.assertEqual(bulk["last_to_exit_ns"], 7_000_000)
            self.assertEqual(bulk["roles"]["reader"],
                             dict(cpu_s_per_mib=1, sampled_peak_kib=8192,
                                  initial_kib=1024, residual_kib=2048))
            self.assertEqual(bulk["roles"]["publisher"]["cpu_s_per_mib"], 2)

    def test_separate_builds_and_stable_quic_controls(self):
        rows = copy.deepcopy(self.rows)
        for row in rows:
            row["profile"]["carrier"] = "ardents-carrier-quic-v2"
        rows[-2]["timing"]["Elapsed"] = 4 * SECOND
        rows[-2]["timing"]["LongestGap"] = 4 * SECOND
        rows[-3]["timing"] = rows[-1]["timing"]
        report = reduce_rows(rows)
        self.assertEqual(report["baseline"]["file"]["body_mib_s"], 16)
        self.assertEqual(report["candidate"]["file"]["body_mib_s"], 8)
        self.assertEqual(report["candidate"]["file"]["drift_percent"], 0)

    def test_exact_drift_both_orders(self):
        rows = copy.deepcopy(self.rows)
        rows[-1]["timing"], rows[-3]["timing"] = rows[-3]["timing"], rows[-1]["timing"]
        self.assertEqual(reduce_rows(rows)["candidate"]["file"]["drift_percent"], 10)
        rows[-1]["timing"]["Elapsed"] += 1
        with self.assertRaisesRegex(ValueError, "drift"):
            reduce_rows(rows)

    def test_disjoint_role_accounting(self):
        for identical in (False, True):
            rows = copy.deepcopy(self.rows)
            roles = rows[-2]["resources"]
            if identical:
                roles["publisher"] = copy.deepcopy(roles["reader"])
            else:
                for sample in roles["publisher"]:
                    sample["cohort"] = roles["reader"][0]["cohort"]
            with self.subTest(identical=identical), self.assertRaisesRegex(ValueError, "shared cohort"):
                reduce_rows(rows)

        # Equal readings are possible. Distinguish the hosts even with the same local ID.
        rows = copy.deepcopy(self.rows)
        roles = rows[-2]["resources"]
        for reader, publisher in zip(roles["reader"], roles["publisher"]):
            publisher.update(cpu_us=reader["cpu_us"], rss_kib=reader["rss_kib"])
        result = reduce_rows(rows)["candidate"]["file"]["roles"]
        self.assertEqual(result["reader"], result["publisher"])

    def test_shared_publication_finishes_after_warm(self):
        rows = copy.deepcopy(self.rows)
        self.assertNotIn("publication", rows[1])
        self.assertEqual(set(rows[1]["outcome"]), {"reader_exit", "clean_terminals"})
        reduce_rows(rows)
        rows[1]["publication"] = rows[2].pop("publication")
        with self.assertRaises(ValueError):
            reduce_rows(rows)

    def test_incomplete_or_inconsistent(self):
        for name, change in {
            "no candidate": lambda r: r.__delitem__(slice(44, None)),
            "missing pair result": lambda r: r[2].pop("publication"),
            "pair withdrawal failed": lambda r: r[2]["publication"].update(withdrawn=False),
            "missing warm": lambda r: r.pop(2),
            "duplicate attempt": lambda r: r.insert(2, r[1]),
            "wrong index": lambda r: r[2].update(index=1),
            "late warm": lambda r: r[2].update(since_cold_ns=30 * SECOND + 1),
            "missing before": lambda r: r.pop(-3),
            "missing after": lambda r: r.pop(),
            "extra retry": lambda r: r.append(r[-2]),
            "profile": lambda r: r[-1]["profile"].update(manifest_sha256="9" * 64),
            "carrier": lambda r: r[1]["profile"].update(carrier="ardents-carrier-quic-v2"),
            "revision": lambda r: r[-2]["build"].update(revision="a" * 40),
            "artifact": lambda r: r[2]["build"].update(artifact_sha256="2" * 64),
            "short payload": lambda r: r[1].update(bytes=65535),
            "bad control": lambda r: r[-3].update(sha256="0" * 64),
            "zero rate": lambda r: r[-1]["timing"].update(Elapsed=0, BytesAfterFirst=0,
                                                          LongestGap=0, LongestGapOffset=0, Windows=0),
            "exchange failed": lambda r: r[-1].update(exchange_ok=False),
            "no window": lambda r: r[-1]["timing"].update(Windows=0),
            "withdrawal": lambda r: r[-2]["publication"].update(withdrawn=False),
            "drift": lambda r: r[-3]["timing"].update(Elapsed=1_100_000_001),
            "gap": lambda r: r[-2]["timing"].update(LongestGapOffset=33 * MIB),
            "exit missing": lambda r: r[2]["outcome"].pop("reader_exit"),
            "publisher failure": lambda r: r[-2]["publication"].update(publish_exit=2),
            "failed tail": lambda r: r[1]["outcome"].update(reader_exit=1),
            "boolean exit": lambda r: r[-2]["outcome"].update(reader_exit=False),
            "no terminal": lambda r: r[-2]["outcome"].update(clean_terminals=0),
            "unjoined": lambda r: r[-2]["publication"].update(joined=False),
            "reserve": lambda r: r[-2]["publication"].update(reserved_bytes=1),
            "missing role": lambda r: r[-2]["resources"].pop("publisher"),
            "CPU reset": lambda r: r[-2]["resources"]["reader"][-1].update(cpu_us=0),
            "changed cohort": lambda r: r[-2]["resources"]["reader"][-1].update(cohort="1" * 64),
            "no residual": lambda r: r[-2]["resources"]["reader"].pop(),
            "lost sample": lambda r: r[-2]["resources"]["reader"].pop(1),
            "missing exit time": lambda r: r[-2]["timing"].update(AfterLast=0),
            "missing RSS": lambda r: r[-2]["resources"]["publisher"][-1].pop("rss_kib"),
        }.items():
            with self.subTest(name=name), self.assertRaises(ValueError):
                rows = copy.deepcopy(self.rows)
                change(rows)
                reduce_rows(rows)

    def test_reject_duplicate_fields(self):
        with self.assertRaisesRegex(ValueError, "duplicate"):
            list(tool["read_records"](['{"reader_exit":1,"reader_exit":0}']))

    def test_exit_failure_keeps_stdout_empty(self):
        rows = copy.deepcopy(self.rows)
        rows[-2]["outcome"]["reader_exit"] = 1
        result = subprocess.run([sys.executable, "-I", "-S", str(SCRIPT)], text=True,
                                input=encode(rows), capture_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("unsuccessful completion", result.stderr)
        self.assertEqual(result.stdout, "")


if __name__ == "__main__":
    if sys.argv[1:] == ["--emit"]:
        sys.stdout.write(encode(batch()))
    else:
        unittest.main()
