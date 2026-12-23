#!/usr/bin/env python3
"""Fail when a CodeQL report has findings on the lines a pull request changes.

    scripts/new-codeql-findings.py <codeql.sarif> <base commit>

CodeQL limits itself to the changed lines on a pull request, but not on one of more than 300 files:
GitHub gives it no diff, and it reports every old finding of the repository as if it were new. So
the lines are worked out here, from git, whatever the size.

A finding counts when the place it is reported at, or a place it is related to (the source of the
data), is on a line the pull request adds or changes, or beside one it deletes. A finding without a
line counts always. The others are printed as notices, never dropped in silence.

Exit codes: 0 no new finding, 1 new findings, 2 bad usage; a report or a diff that cannot be read
ends in an error, never in a pass.
"""
import json
import re
import subprocess
import sys

HUNK = re.compile(r"^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@")


def changed_lines(diff):
    """The changed lines of each file, from the text of `git diff -U0 --no-prefix`."""
    changed, lines, left = {}, set(), 0
    for line in diff.split("\n"):
        hunk = HUNK.match(line)
        if hunk:
            start, count = int(hunk[1]), int(hunk[2] or 1)
            # Nothing is left of a deletion: the lines on both sides of it stand for it.
            lines.update(range(start, start + count) if count else (start, start + 1))
            left = count
        elif left and line.startswith("+"):
            left -= 1  # text of the file, whatever it looks like
        elif line.startswith('+++ "'):
            raise ValueError(f"a file name git has to quote: {line[4:]}")
        elif line.startswith("+++ "):
            lines = changed.setdefault(line[4:].rstrip("\t"), set())
    return changed


def places(finding):
    """Where a finding is and what it is related to, as (file, first line, last line)."""
    for location in finding.get("locations", []) + finding.get("relatedLocations", []):
        place = location.get("physicalLocation", {})
        region = place.get("region", {})
        first = region.get("startLine")
        yield place.get("artifactLocation", {}).get("uri"), first, region.get("endLine", first)


def is_new(finding, changed):
    """Whether a finding touches a changed line, or cannot be placed."""
    where = list(places(finding))
    if not where or where[0][0] is None or where[0][1] is None:
        return True
    return any(first is not None and not changed.get(file, set()).isdisjoint(range(first, last + 1))
               for file, first, last in where)


def main(argv):
    if len(argv) != 3:
        print(__doc__, file=sys.stderr)
        return 2
    with open(argv[1], encoding="utf-8") as report:
        findings = [f for run in json.load(report)["runs"] for f in run["results"]]
    diff = subprocess.run(["git", "-c", "core.quotePath=false", "diff", "-U0", "--no-prefix", "--no-ext-diff",
                           "--no-color", "--text", argv[2], "HEAD"], check=True, stdout=subprocess.PIPE).stdout
    changed = changed_lines(diff.decode("utf-8", "replace"))
    new = 0
    for finding in findings:
        fresh = is_new(finding, changed)
        new += fresh
        file, line, _ = next(places(finding), (None, None, None))
        print(f"::{'error' if fresh else 'notice'} file={file},line={line}::{'' if fresh else 'Not from this PR: '}"
              f"{finding.get('ruleId')}: {finding['message'].get('text', '')}".replace("\n", " "))
    print(f"{new} new of {len(findings)} findings")
    return 1 if new else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
