"""Shared, conservative source inventory hints. These are not legal conclusions."""
import os
import re


PATTERNS = [
    (re.compile(r"Eclipse Public License", re.I), "EPL-2.0"),
    (re.compile(r"Apache License", re.I), "Apache-2.0"),
    (re.compile(r"MIT License|Permission is hereby granted, free of charge", re.I), "MIT"),
    (re.compile(r"BSD 2-Clause", re.I), "BSD-2-Clause"),
    (re.compile(r"BSD 3-Clause|Neither the name of", re.I), "BSD-3-Clause"),
    (re.compile(r"Mozilla Public License", re.I), "MPL-2.0"),
    (re.compile(r"ISC License|Permission to use, copy, modify, and/or distribute", re.I), "ISC"),
]


def scan_go_licenses(directory):
    """Return (detected label or None, found candidate license text file).

    Do not interpret NOTICE as the governing license. Several conflicting or
    unrecognized files require review rather than guessing AND/OR semantics.
    """
    if not directory or not os.path.isdir(directory):
        return None, False
    labels = set()
    try:
        names = sorted(os.listdir(directory))
    except OSError:
        return None, False
    for name in names:
        if not name.upper().startswith(("LICENSE", "LICENCE", "COPYING")):
            continue
        path = os.path.join(directory, name)
        if not os.path.isfile(path) or os.path.islink(path):
            continue
        try:
            with open(path, "r", encoding="utf-8", errors="replace") as handle:
                text = handle.read(200000)
        except OSError:
            return None, True
        candidates = {label for pattern, label in PATTERNS if pattern.search(text)}
        if len(candidates) != 1:
            return None, True
        labels.update(candidates)
    if not labels:
        return None, False
    return (next(iter(labels)) if len(labels) == 1 else None), True
