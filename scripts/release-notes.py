"""Prints the release notes for a tag from CHANGELOG.md.

    python3 scripts/release-notes.py v0.4.0 > notes.md

Takes the section under "## <tag> (...)" and joins wrapped lines, because GitHub shows
every line break in release notes. Exits with an error if the tag has no section, so a
release cannot go out without notes.
"""

import re
import sys
from pathlib import Path


def notes(changelog: str, tag: str) -> str:
    lines, found = [], False
    for line in changelog.splitlines():
        if line.startswith("## "):
            if found:
                break
            found = line.split()[1] == tag
            continue
        if found:
            lines.append(line)
    if not found:
        raise SystemExit(f"CHANGELOG.md has no section for {tag}")
    out: list[str] = []
    for line in lines:
        starts_block = re.match(r"\s*$|#|\s*(- |\* |\d+\. )|\(|```", line) is not None
        if out and out[-1].strip() and not starts_block:
            out[-1] = out[-1].rstrip() + " " + line.strip()  # a wrapped line
        else:
            out.append(line.rstrip())
    text = "\n".join(out).strip()
    if not text:
        raise SystemExit(f"CHANGELOG.md's section for {tag} is empty")
    return text + "\n"


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: release-notes.py TAG")
    root = Path(__file__).resolve().parents[1]
    sys.stdout.buffer.write(notes((root / "CHANGELOG.md").read_text(encoding="utf-8"), sys.argv[1]).encode("utf-8"))
