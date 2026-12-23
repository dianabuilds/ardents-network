"""Exercise the same selection and final decision scripts that run on Ubuntu CI."""

import os
from pathlib import Path
import runpy
import subprocess
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = (ROOT / ".github/workflows/quality.yml").read_text()
QUALITY = runpy.run_path(str(ROOT / "scripts/quality.py"))


def block(after):
    body = WORKFLOW.split(after, 1)[1].split("        run: |\n", 1)[1]
    return textwrap.dedent(body.split("\n      - name:", 1)[0].split("\n  portable:", 1)[0])


class Profiles(unittest.TestCase):
    def test_allowlist_and_mixed_changes(self):
        choose = QUALITY["profile"]
        def edit(path):
            return path, b"100644", b"100644"

        docs = [edit("AGENTS.md"), edit("docs/change.md"), edit(".github/ISSUE_TEMPLATE/task.md")]
        self.assertEqual(choose(docs), "docs")
        tools = docs + [edit("scripts/dev.py"), edit("internal/architecture/development_commands_test.go")]
        self.assertEqual(choose(tools), "tools")
        self.assertEqual(choose([("scripts/standctl/standctl", b"100755", b"100755")]), "tools")
        self.assertEqual(choose([]), "full")
        for path in ("internal/domain/owner.go", "cmd/tool/main.go", "Makefile", "go.mod", "go.sum",
                     ".github/workflows/quality.yml", "scripts/quality.py", "scripts/test_quality.py",
                     "scripts/test-guest-clock.py", "docs/development/ownership.json", "unknown"):
            self.assertEqual(choose(tools + [edit(path)]), "full", path)
        self.assertEqual(choose([("docs/code.md", b"100644", b"120000")]), "full")

    def test_real_git_snapshots(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            def git(*args):
                return subprocess.check_output(["git", "-c", "user.name=Test", "-c",
                    "user.email=test@example.invalid", *args], cwd=repo, text=True).strip()

            def commit():
                git("add", ".")
                git("commit", "-qm", "fixture")
                return git("rev-parse", "HEAD")

            def decision(event="workflow_dispatch", head="", success=True):
                output = repo / ".git" / "result"
                output.write_text("")
                script = block("        id: scope").replace("scripts/quality.py", '"$SELECTOR"')
                env = dict(os.environ, EVENT=event, PR_HEAD=head, GITHUB_OUTPUT=str(output),
                           SELECTOR=str(ROOT / "scripts/quality.py"))
                run = subprocess.run(["bash", "-c", script], cwd=repo, env=env, capture_output=True, text=True)
                self.assertEqual(run.returncode == 0, success, run.stderr)
                return dict(line.split("=", 1) for line in output.read_text().splitlines())

            git("init", "-q")
            (repo / "README.md").write_text("[target](docs/topic.md#title) [old](absent.md)\n")
            (repo / "docs").mkdir()
            topic = repo / "docs/topic.md"
            topic.write_text("# Title\n")
            (repo / "code.go").write_text("package demo\n")
            base = commit()
            git("update-ref", "refs/remotes/origin/dev", base)
            self.assertEqual(decision()["profile"], "full")
            topic.write_text("# Title\nMore text\n")
            head = commit()
            self.assertEqual(decision()["profile"], "docs")
            git("checkout", "-qb", "target", base)
            (repo / "product.go").write_text("package demo\n")
            target = commit()
            git("merge", "-q", "--no-ff", "-m", "merge", head)
            self.assertEqual(decision()["profile"], "full")
            pr = decision("pull_request", head)
            self.assertEqual((pr["profile"], pr["base"]), ("docs", target))
            decision("pull_request", base, success=False)
            git("update-ref", "refs/remotes/origin/dev", git("rev-parse", "HEAD"))
            (repo / "scripts").mkdir()
            (repo / "scripts/dev.py").write_text("pass\n")
            commit()
            self.assertEqual(decision()["dev"], "true")
            self.assertEqual(decision()["profile"], "tools")
            (repo / "code.go").rename(repo / "docs/code.md")
            commit()
            self.assertEqual(decision()["profile"], "full")
            topic.write_text("# Removed\n~~~sh\n# Title\n~~~\n")
            commit()
            decision(success=False)
            topic.write_text("# Title\n~~~sh\n[example](absent.md)\n~~~\n")
            commit()
            decision()
            topic.write_text("# Title\n~~~\n")
            commit()
            decision(success=False)

    def test_required_status(self):
        def passes(**values):
            env = dict(SELECTION="success", GROUP_RESULT="skipped", POWERSHELL_RESULT="skipped",
                       FULL_RESULT="skipped", RACE_RESULT="skipped", PORTABLE_RESULT="skipped")
            env.update(values)
            with tempfile.TemporaryDirectory() as tmp:
                summary = Path(tmp) / "summary.md"
                env["GITHUB_STEP_SUMMARY"] = str(summary)
                result = subprocess.run(["bash", "-c", block("  go:\n")], env=env)
                report = summary.read_text(encoding="utf-8")
                self.assertIn(f"## Quality · {env['PROFILE'] or 'unknown'}", report)
                self.assertIn(f"| Ubuntu static and runtime | {env['FULL_RESULT']} |", report)
                self.assertIn(f"| Windows and macOS | {env['PORTABLE_RESULT']} |", report)
                return result.returncode == 0

        for profile in ("docs", "tools"):
            self.assertTrue(passes(PROFILE=profile))
            self.assertFalse(passes(PROFILE=profile, SELECTION="failure"))
            self.assertFalse(passes(PROFILE=profile, GROUP_RESULT="failure"))
        self.assertFalse(passes(PROFILE=""))
        self.assertFalse(passes(PROFILE="unknown"))
        full = dict(PROFILE="full", COUNT="0", POWERSHELL="false",
                    FULL_RESULT="success", RACE_RESULT="success", PORTABLE_RESULT="success")
        self.assertTrue(passes(**full))
        self.assertFalse(passes(**dict(full, COUNT="")))
        self.assertFalse(passes(**dict(full, POWERSHELL="true")))
        self.assertFalse(passes(**dict(full, COUNT="1")))
        full.update(COUNT="1", GROUP_RESULT="success", POWERSHELL="true", POWERSHELL_RESULT="success")
        self.assertTrue(passes(**full))
        for key in ("SELECTION", "GROUP_RESULT", "POWERSHELL_RESULT", "FULL_RESULT", "RACE_RESULT", "PORTABLE_RESULT"):
            for result in ("skipped", "cancelled", "failure"):
                self.assertFalse(passes(**dict(full, **{key: result})), (key, result))


if __name__ == "__main__":
    unittest.main()
