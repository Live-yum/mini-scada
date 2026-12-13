#!/usr/bin/env python3
"""Build a local MGP inventory; byte-identical files retain all aliases."""
import argparse
import hashlib
import json
import os
from pathlib import Path


def build(roots, output):
    entries = {}
    for root in roots:
        root = root.resolve(strict=True)
        if not root.is_dir():
            raise ValueError(f"Not a directory: {root}")
        candidates = sorted(root.rglob("*"), key=lambda p: (p.as_posix().casefold(), p.as_posix()))
        count = 0
        for path in candidates:
            if path.suffix.casefold() != ".mgp" or path.is_symlink() or not path.is_file():
                continue
            path = path.resolve(strict=True)
            if not path.is_relative_to(root):
                continue
            digest = hashlib.sha256()
            size = 0
            with path.open("rb") as source:
                while chunk := source.read(1024 * 1024):
                    digest.update(chunk)
                    size += len(chunk)
            sha = digest.hexdigest()
            alias = f"{root.name}/{path.relative_to(root).as_posix()}"
            if size == 0:
                raise ValueError(f"Empty MGP: {alias}")
            try:
                relative = os.path.relpath(path, output.parent)
            except ValueError:  # Windows volumes can differ.
                relative = str(path)
            entry = entries.setdefault(sha, dict(name=path.name, path=relative, sha256=sha, bytes=size, sources=[]))
            if alias not in entry["sources"]:
                entry["sources"].append(alias)
            count += 1
        if count == 0:
            raise ValueError(f"No MGP files in: {root}")
    if not entries:
        raise ValueError("Empty MGP corpus")
    return list(entries.values())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("roots", nargs="+", type=Path, help="Previously extracted local directories")
    parser.add_argument("-o", "--output", required=True, type=Path)
    args = parser.parse_args()
    output = args.output.resolve()
    try:
        entries = build(args.roots, output)
        output.parent.mkdir(parents=True, exist_ok=True)
        # Never replace the operator's previous inventory without notice.
        with output.open("x", encoding="utf-8") as stream:
            json.dump(entries, stream, ensure_ascii=False, indent=2)
            stream.write("\n")
    except (OSError, ValueError) as exc:
        parser.exit(2, f"{exc}\n")
    print(f"{len(entries)} distinct MGP contents")


if __name__ == "__main__":
    main()
