"""Shared, conservative source inventory hints. These are not legal conclusions."""
import hashlib
import os
import re


# Source-level matching hints only. For uncommon BSD formatting and the
# Unlicense, match the *complete* file bytes, including all headers. Never
# infer terms from a module name, a path or the absence of a third clause.
# Review procedure and remaining mixed-license cases: docs/verification/source-inventory.md.
REVIEWED_TEXT = {
    "2eb550be6801c1ea434feba53bf6d12e7c71c90253e0a9de4a4f46cf88b56477": "BSD-3-Clause",  # github.com/pmezard/go-difflib@v1.0.0
    "2be1b548b0387ca8948e1bb9434e709126904d15f622cc2d0d8e7f186e4d122d": "BSD-2-Clause",  # github.com/gorilla/websocket@v1.5.3
    "69ce77f2b1c9c608d27f2d749b0e7d0c13960ed3b0dc07b973ac940e362e5d9c": "BSD-2-Clause",  # gopkg.in/check.v1@v0.0.0-20161208181325-20d25e280405
    "1c77905db36f407e0fdb513f97f1f2a3f2282049ca273637841face982d5d003": "BSD-3-Clause",  # modernc.org/cc/v4@v4.21.4
    "343748b20da2ceb739c1ab7b85fe16f6fe4b67fad88fea40c5835a08383d8ffe": "BSD-3-Clause",  # modernc.org/ccgo/v4@v4.19.2
    "7dc07397727fc500d5ce768d724e4d555eee8fb7687f421fd40d72249868b0ca": "BSD-3-Clause",  # modernc.org/fileutil@v1.3.0
    "95ff867eb55a56935fa7492406cfa953fb7c13ca73f4c0a86ae05756b4605600": "BSD-3-Clause",  # modernc.org/libc@v1.55.3
    "bfa9bf72a72ca009fd62a8f84fca3dca67e51d93af96352723646599898b6cf5": "BSD-3-Clause",  # modernc.org/mathutil@v1.6.0
    "59895e669f48f168b6b858358f6005779cdf40a265f7828813061b56af67b496": "BSD-3-Clause",  # modernc.org/memory@v1.8.0
    "7a0dd90f1d1c8fa80d03c1806bdd8e4dca7285fae9b4a34f2c4a8a2552fdd77c": "BSD-3-Clause",  # modernc.org/opt@v0.1.3
    "7bc9df688c16dd8e64463ec0ad66728730a0e1a70a1dbda3dcbcd8a9b45bfaab": "BSD-3-Clause",  # modernc.org/sortutil@v1.2.0
    "0f594b710bedb0335b15155204150cb1aac98e76144b52b852b43ce6a65eaaad": "BSD-3-Clause",  # modernc.org/strutil@v1.2.0
    "7e12e5df4bae12cb21581ba157ced20e1986a0508dd10d0e8a4ab9a4cf94e85c": "Unlicense",  # nullprogram.com/x/optparse@v1.0.0
}

# Known mixed source releases may contain just one recognisable pattern
# even though the remainder names separately licensed files. Do not convert
# that weak match into a single SPDX identifier.
REVIEW_REQUIRED = {
    "c866aafb79e8d5885eabb9d44a0105c8fcca35d26c5088025b131a908458a8af",  # github.com/apache/thrift@v0.25.0
}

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
        if not name.upper().startswith(("LICENSE", "LICENCE", "COPYING", "UNLICENSE")):
            continue
        path = os.path.join(directory, name)
        if not os.path.isfile(path) or os.path.islink(path):
            continue
        try:
            with open(path, "rb") as handle:
                contents = handle.read(200001)
        except OSError:
            return None, True
        if len(contents) > 200000:
            return None, True
        digest = hashlib.sha256(contents).hexdigest()
        if digest in REVIEW_REQUIRED:
            return None, True
        if digest in REVIEWED_TEXT:
            labels.add(REVIEWED_TEXT[digest])
            continue
        if name.upper().startswith("UNLICENSE"):
            # An unrecognised file with this name is not itself a grant.
            return None, True
        text = contents.decode("utf-8", errors="replace")
        candidates = {label for pattern, label in PATTERNS if pattern.search(text)}
        if len(candidates) != 1:
            return None, True
        labels.update(candidates)
    if not labels:
        return None, False
    return (next(iter(labels)) if len(labels) == 1 else None), True
