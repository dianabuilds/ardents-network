"""Choose the quality profile for a checked-out GitHub integration candidate."""

import io
import posixpath
import re
import subprocess
import sys
from urllib.parse import unquote, urlsplit

DEV = {"scripts/dev.py", "internal/architecture/development_commands_test.go"}
STAND = {"scripts/standctl/standctl", "scripts/standctl/host.py", "scripts/standctl/test_sync.py"}


def git(*args):
    return subprocess.check_output(["git", *args])


def documentation(path):
    return path in {"AGENTS.md", "CONTEXT.md", "CONTRIBUTING.md", "README.md"} or (
        path.endswith(".md") and path.startswith(("docs/", ".github/ISSUE_TEMPLATE/", "scripts/"))
    )


def changes(base):
    # Preserve both sides of renames, file modes and unusual path characters.
    fields = git("diff", "--raw", "--no-renames", "-z", base, "HEAD", "--").split(b"\0")
    for i in range(0, len(fields) - 1, 2):
        before, after, _, _, _ = fields[i].split()
        yield fields[i + 1].decode(), before[1:], after


def profile(diff):
    if not diff:
        return "full"
    tools = False
    for path, before, after in diff:
        expected = b"100755" if path == "scripts/standctl/standctl" else b"100644"
        if before not in (b"000000", expected) or after != expected:
            return "full"
        if path in DEV or path in STAND:
            tools = True
        elif not documentation(path):
            return "full"
    return "tools" if tools else "docs"


def prose(text):
    lines = []
    fence = None
    for line in text.splitlines():
        marker = re.match(r"^\s*(`{3,}|~{3,})", line)
        if marker:
            if not fence:
                fence = marker[1]
            elif line.strip().startswith(fence) and not line.strip().strip(fence[0]):
                fence = None
        elif not fence:
            lines.append(line)
    return "\n".join(lines), fence


def anchors(text):
    names = set(re.findall(r'<a (?:name|id)="([^"]+)"', text))
    for title in re.findall(r"^#{1,6} +(.+)$", text, re.MULTILINE):
        slug = re.sub(r"[^\w -]", "", title.lower().strip()).replace(" ", "-")
        name = slug
        index = 0
        while name in names:
            index += 1
            name = f"{slug}-{index}"
        names.add(name)
    return names


def document_errors(ref):
    # Check links against tracked objects, including inbound links from unchanged docs.
    tree, blobs = set(), {}
    for entry in git("ls-tree", "-r", "-t", "-z", ref).split(b"\0"):
        if entry:
            meta, name = entry.split(b"\t", 1)
            _, kind, oid = meta.split()
            path = name.decode()
            tree.add(path)
            if kind == b"blob" and documentation(path):
                blobs[path] = oid
    # Read every document in one Git invocation, even for paths with newlines.
    batch = io.BytesIO(subprocess.check_output(["git", "cat-file", "--batch"],
                       input=b"".join(oid + b"\n" for oid in blobs.values())))
    docs = {}
    for path in blobs:
        size = int(batch.readline().split()[2])
        text = batch.read(size).decode()
        batch.read(1)
        if not text.strip():
            yield path, "empty document"
        docs[path], fence = prose(text)
        if fence:
            yield path, "unclosed code fence"
    headings = {p: anchors(text) for p, text in docs.items()}
    for path, text in docs.items():
        for line in text.splitlines():
            for link in re.findall(r"\]\(([^\s)]+)", line):
                url = urlsplit(link)
                if url.scheme or url.netloc:
                    continue
                target = unquote(url.path)
                dest = path
                if target:
                    dest = posixpath.normpath(posixpath.join(posixpath.dirname(path), target)).lstrip("/")
                if dest not in tree and dest != ".":
                    yield path, "missing target " + link
                elif url.fragment and dest in headings and unquote(url.fragment) not in headings[dest]:
                    yield path, "missing heading " + link


def main(base):
    # A baseline or a branch that cannot fast-forward dev needs the full gate.
    diff = list(changes(base))
    selected = profile(diff) if git("merge-base", base, "HEAD").decode().strip() == base else "full"
    paths = {path for path, _, _ in diff}
    if paths:
        errors = set(document_errors("HEAD")) - set(document_errors(base))
        if errors:
            sys.exit("\n".join(f"{path}: {message}" for path, message in sorted(errors)))
    print("profile=" + selected)
    print("dev=" + str(bool(paths & DEV)).lower())
    print("stand=" + str(bool(paths & STAND)).lower())


if __name__ == "__main__":
    main(sys.argv[1])
