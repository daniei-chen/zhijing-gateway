#!/usr/bin/env python3
"""Reject workbench bundles carrying the known vulnerable vendor versions."""

import json
import re
import sys
from pathlib import Path


DEPENDENCIES = {
    "DOMPurify": (re.compile(r"\bDOMPurify\s+(\d+\.\d+\.\d+(?:-[\w.-]+)?)"), (3, 5, 1)),
    "vue-i18n": (re.compile(r"\bvue-i18n\s+v(\d+\.\d+\.\d+(?:-[\w.-]+)?)"), (11, 4, 25)),
}


def verify(dist: Path) -> dict[str, list[str]]:
    if not (dist / "index.html").is_file():
        raise ValueError("workbench index.html is missing")
    found = {name: set() for name in DEPENDENCIES}
    for path in dist.rglob("*.js"):
        source = path.read_text(encoding="utf-8")
        for name, (pattern, minimum) in DEPENDENCIES.items():
            for version in pattern.findall(source):
                parts = tuple(int(part) for part in version.split("-")[0].split("."))
                if "-" in version or parts < minimum:
                    raise ValueError(f"{path.relative_to(dist)} contains unsupported {name} {version}")
                found[name].add(version)
    missing = [name for name, versions in found.items() if not versions]
    if missing:
        raise ValueError(f"missing vendor version evidence for {', '.join(missing)}")
    return {name: sorted(versions) for name, versions in found.items()}


if __name__ == "__main__":
    try:
        if len(sys.argv) != 2:
            raise ValueError("usage: verify-workbench-dependencies.py DIST")
        print(json.dumps(verify(Path(sys.argv[1])), ensure_ascii=False))
    except (ValueError, OSError) as error:
        sys.exit(f"workbench dependency check failed: {error}")
