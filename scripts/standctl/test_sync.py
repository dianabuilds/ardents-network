"""Local client and handler integration. No SSH connection or Docker daemon."""
import hashlib
import io
import json
import os
from pathlib import Path
import runpy
import shlex
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parent
CLIENT = runpy.run_path(str(HERE / "standctl"))
HOST = runpy.run_path(str(HERE / "host.py"))


def sha(data):
    return hashlib.sha256(data).hexdigest()


class SyncTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.home = Path(temporary.name)
        self.root = self.home / ".local/share/standctl"
        self.root.mkdir(parents=True)
        self.cache = self.root / "objects-v1"
        self.repo = self.home / "repo"
        self.repo.mkdir()
        self.git("init", "-q")
        self.git("config", "user.name", "Test")
        self.git("config", "user.email", "test@example.invalid")
        self.git("config", "core.filemode", "true")
        self.config = self.home / "hosts.json"
        self.config.write_text(json.dumps({"hosts": {"test": {"ssh": "test"}}}))
        self.env = dict(os.environ, HOME=str(self.home), PATH=str(self.home) + ":" + os.environ["PATH"])
        self.stub("ssh", "exec " + shlex.join([sys.executable, "-I", str(HERE / "host.py")]))
        self.stub("docker", """
case "$3 $4 $5" in
    "info --format {{json"*) echo '{"ID":"local","NCPU":2,"MemTotal":4000000000}' ;;
    "info --format {{.ID}}") echo local ;;
    "compose version --short") echo test ;;
    "compose --project-directory "*) test -f "$ARDENTS_DIAGNOSTIC_SOURCE/compose.yaml" ;;
    *" ls "*) exit 0 ;;
    *) exit 2 ;;
esac""")
        (self.repo / "compose.yaml").write_text("services: {}\n")

    def stub(self, name, body):
        path = self.home / name
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o700)

    def git(self, *args):
        return CLIENT["git_at"](self.repo, *args, stdout=subprocess.PIPE).stdout.strip()

    def commit(self):
        self.git("add", "-A")
        self.git("-c", "commit.gpgsign=false", "commit", "-qm", "test")

    def cli(self, *args, fail=False):
        result = subprocess.run(
            [sys.executable, str(HERE / "standctl"), "--config", str(self.config), *args],
            cwd=self.repo, env=self.env, text=True, capture_output=True, timeout=30,
        )
        self.assertEqual(result.returncode != 0, fail, result.stderr)
        return result

    def acquire(self, *args):
        result = self.cli("acquire", *args)
        self.reference = result.stdout.strip()
        status = self.cli("status").stdout.split()
        self.assertEqual(status[1], "leased")
        self.base = self.root / ("standctl-" + status[-1])
        return result.stderr

    def release(self):
        self.cli("release", self.reference)
        self.assertFalse(self.base.exists())
        self.assertIn("free", self.cli("status").stdout)

    def test_git_snapshot(self):
        (self.repo / ".gitattributes").write_text("ignored export-ignore\nversion export-subst\n")
        (self.repo / "ignored").write_bytes(b"ignored")
        (self.repo / "version").write_text("$Format:%H$")
        (self.repo / "old").write_bytes(b"first")
        (self.repo / "copy").write_bytes(b"first")
        (self.repo / "empty").touch()
        long = "д" * 65
        (self.repo / long).write_bytes(b"long")
        (self.repo / "link").symlink_to("copy")
        self.commit()
        (self.repo / "untracked").touch()
        self.assertIn("files_sent=5 ", self.acquire())
        source = self.base / "source"
        self.assertFalse((source / "ignored").exists())
        self.assertFalse((source / "untracked").exists())
        self.assertEqual((source / "version").read_bytes(), self.git("rev-parse", "HEAD"))
        self.assertEqual((source / long).read_bytes(), b"long")
        self.assertEqual((source / "link").readlink(), Path("copy"))
        self.assertEqual((source / "empty").stat().st_size, 0)
        (source / "old").write_bytes(b"mutated")
        (source / "extra").touch()
        self.release()
        self.assertIn("content_bytes=0 ", self.acquire())
        self.assertFalse((self.base / "source/extra").exists())
        self.assertEqual((self.base / "source/old").read_bytes(), b"first")
        self.release()
        (self.repo / "old").rename(self.repo / "new")
        (self.repo / "new").chmod(0o755)
        (self.repo / long).unlink()
        (self.repo / "copy").write_bytes(b"changed")
        self.commit()
        self.assertIn("content_bytes=47 ", self.acquire())  # changed + substituted commit
        self.assertFalse((self.base / "source/old").exists())
        self.assertFalse((self.base / "source" / long).exists())
        self.assertTrue((self.base / "source/new").stat().st_mode & 0o111)
        self.assertEqual((self.base / "source/link").read_bytes(), b"changed")
        self.release()
        bad = self.cache / sha(b"first")
        bad.write_bytes(b"wrong")
        self.assertIn("content_bytes=5 ", self.acquire())
        self.assertEqual(bad.read_bytes(), b"first")
        self.release()
        self.assertIn("content_bytes=0 ", self.cli("run", "--", "true").stderr)
        self.assertIn("free", self.cli("status").stdout)

    def test_empty_artifact_option_never_contacts_host(self):
        self.commit()
        self.stub("ssh", 'touch "$HOME/contacted"\nexit 1')
        for arg in ("", "  "):
            self.cli("acquire", "--artifacts", arg, fail=True)
        self.assertFalse((self.home / "contacted").exists())
        self.assertFalse((self.root / "lease.json").exists())
        self.assertFalse(self.cache.exists())

    def test_unreadable_object(self):
        self.commit()
        self.acquire()
        self.release()
        data = (self.repo / "compose.yaml").read_bytes()
        obj = self.cache / sha(data)
        obj.chmod(0)
        self.assertIn(f"content_bytes={len(data)} ", self.acquire())
        self.assertEqual(obj.stat().st_mode & 0o777, 0o600)
        self.assertEqual(obj.read_bytes(), data)
        self.release()
        self.assertIn("content_bytes=0 ", self.acquire())
        self.release()

    def reject_compose(self):
        for args in (("ps",), ("up",), ("exec", "--", "true")):
            self.cli(args[0], self.reference, *args[1:], fail=True)
            self.assertEqual(self.cli("status").stdout.split()[1], "leased")

    def test_truncated_binary(self):
        binary = self.home / "short"
        manifest = self.home / "manifest.json"
        for invalid in (b"\x7fELF\x02\x01", b"\x7fELF\x02\x01" + bytes(58)):
            binary.write_bytes(invalid)
            manifest.write_text(json.dumps([{"name": "short", "sha256": sha(invalid)}]))
            with self.assertRaises(CLIENT["StandError"]):
                CLIENT["make_artifacts"](manifest, io.BytesIO())
            with self.assertRaises(HOST["StandError"]):
                HOST["check_payloads"](io.BytesIO(invalid), {sha(invalid): (len(invalid), [0])},
                                       "artifacts")

    def test_artifacts(self):
        self.commit()
        self.assertNotIn("content_bytes", self.acquire("--no-source"))
        self.assertEqual(list(self.base.iterdir()), [self.base / "evidence"])
        self.assertFalse(self.cache.exists())
        self.reject_compose()
        self.release()
        manifest = self.home / "manifest.json"
        main = self.home / "main.go"
        main.write_text("package main\nfunc main() {}\n")
        subprocess.run(
            ["go", "build", "-trimpath", "-buildvcs=false", "-o", str(self.home / "one"), str(main)],
            env=dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0", GOPROXY="off"),
            cwd=self.home, check=True, timeout=120,
        )
        binary = (self.home / "one").read_bytes()
        files = {"one": binary, "two": binary + b"b"}
        for expected in (len(binary) * 2 + 1, 0, len(binary) + 2):
            if expected == len(binary) + 2:
                files["two"] += b"c"
            for name, data in files.items():
                (self.home / name).write_bytes(data)
            pins = [{"name": name, "sha256": sha(data)} for name, data in files.items()]
            manifest.write_text(json.dumps(pins))
            self.assertIn(f"content_bytes={expected} ", self.acquire("--artifacts", manifest))
            self.assertFalse((self.base / "source").exists())
            if expected == 0:
                self.reject_compose()
            self.assertEqual((self.base / "artifacts/two").read_bytes(), files["two"])
            self.release()
        (self.home / "one").write_bytes(files["two"])
        self.cli("acquire", "--artifacts", manifest, fail=True)
        self.assertIn("free", self.cli("status").stdout)

    def test_private_files_and_links(self):
        for name, body in (("test.log", b"log"), ("id_rsa", b"key"),
                           ("file", b"x" * 262130 + b"\n-----BEGIN PRIVATE KEY-----\n")):
            (self.repo / name).write_bytes(body)
            self.commit()
            self.cli("acquire", fail=True)
            self.assertFalse((self.cache / sha(body)).exists())
            (self.repo / name).unlink()
        (self.repo / "outside").symlink_to("../outside")
        self.commit()
        self.cli("acquire", fail=True)
        self.assertIn("free", self.cli("status").stdout)

    def test_published_fixtures(self):
        for path, key in HOST["TEST_VECTORS"].items():
            self.assertEqual(sha((HERE.parents[1] / path).read_bytes()), key)
            member = tarfile.TarInfo(path)
            HOST["check_name"](member, key, "source")
            for name, digest in ((path, "a" * 64), (path, None), ("moved", key)):
                with self.assertRaises(HOST["StandError"]):
                    HOST["check_name"](tarfile.TarInfo(name), digest, "source")
            member.type = tarfile.SYMTYPE
            member.linkname = "copy"
            with self.assertRaises(HOST["StandError"]):
                HOST["check_name"](member, key, "source")

    def test_relocated_cache_hit(self):
        path, key = next(iter(HOST["TEST_VECTORS"].items()))
        fixture = self.repo / path
        fixture.parent.mkdir(parents=True)
        data = (HERE.parents[1] / path).read_bytes()
        self.assertEqual(sha(data), key)
        fixture.write_bytes(data)
        self.commit()
        self.acquire()
        self.release()
        self.assertIn("content_bytes=0 ", self.acquire())
        self.release()
        fixture.rename(self.repo / "moved")
        self.commit()
        self.cli("acquire", fail=True)
        (self.repo / "moved").unlink()
        fixture.write_bytes(b"changed")
        self.commit()
        self.cli("acquire", fail=True)
        self.assertFalse((self.cache / sha(b"changed")).exists())
        self.assertIn("free", self.cli("status").stdout)

    def test_interrupted_or_corrupt(self):
        self.commit()
        self.acquire("--no-source")
        archive = io.BytesIO(subprocess.check_output(["git", "archive", "HEAD"], cwd=self.repo))
        size, digest, blocks, plan = CLIENT["describe"](archive)
        body = b"".join(archive.getvalue()[pos:pos+n] for pos, n in blocks.values())
        request = dict(action="sync", kind="source", size=size, plan_size=len(plan),
                       token=self.reference.split(":")[1], sha256=digest)
        for suffix, checksum in ((body[:-1], digest), (body, "0" * 64),
                                 (b"x" * len(body), digest), (body + b"x", digest)):
            result = subprocess.run(
                [sys.executable, "-I", str(HERE / "host.py")], env=self.env,
                input=CLIENT["header"](dict(request, sha256=checksum)) + plan + suffix,
                capture_output=True, timeout=10,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse((self.base / "source").exists())
            self.assertFalse(list(self.cache.iterdir()))
        self.release()
        self.acquire()
        self.release()

    def test_eviction(self):
        self.cache.mkdir()
        old = self.cache / sha(b"old")
        old.write_bytes(b"old")
        new = sha(b"new")
        retain = HOST["retain"]
        with tempfile.NamedTemporaryFile(dir=self.home) as archive:
            archive.write(b"new")
            with mock.patch.dict(retain.__globals__, CACHE_BYTES=5):
                retain(self.cache, archive, {new: (3, [0])}, {new})
        self.assertFalse(old.exists())
        self.assertEqual((self.cache / new).read_bytes(), b"new")


if __name__ == "__main__":
    unittest.main()
