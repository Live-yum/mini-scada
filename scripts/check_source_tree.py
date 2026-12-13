"""Check the Git index for local data before distributing a source tree."""
from hashlib import sha256
from pathlib import PurePosixPath
from subprocess import check_output

FIXTURES = {
    "internal/mgp/testdata/fixtures/fixture_line.mgp": "06f392fe93ebab0b87ecc8bce6c71a6d18c8910ee8ee7d4dfa243dec72f4b339",
    "internal/mgp/testdata/fixtures/fixture_rect.mgp": "10b21b68565857f1ea335dd1ac8dd232047c372f6d9f6a03d5e9cf51b730687e",
    "internal/mgp/testdata/fixtures/fixture_text.mgp": "d1ed76ba2eb527bc2992be70aa6b6bf557f2f4d1c1efa11640d7eb5789107e93",
    "internal/mgp/testdata/fixtures/Untitled0fixture_blank.mgp": "93165d65801006445d306a6e0df9f2b56ce602443c1cf747b22cadb6b382217d"
}


def main():
    paths = set(check_output(["git", "ls-files", "-z"]).decode().split("\0")) - {""}
    rejected = set(FIXTURES) - paths
    for path in paths:
        item = PurePosixPath(path.lower())
        if path in FIXTURES:
            if sha256(check_output(["git", "show", ":" + path])).hexdigest() != FIXTURES[path]:
                rejected.add(path)
        elif (item.parts[0] in {"data", ".tmp", "import-spool", "mgp-worker", "artifacts"}
              or item.suffix in {".mgp", ".db", ".sqlite", ".sqlite3", ".zip", ".pem",
                                 ".pfx", ".key", ".xlsx", ".ini", ".log", ".7z"}
              or item.name in {".env", ".runtime.json"}
              or path.startswith(("web/dist/", "web/test-results/", "web/playwright-report/"))):
            rejected.add(path)
    if rejected:
        raise SystemExit(f"Review {len(rejected)} local data files or changed fixtures in the index")
    print(f"Checked {len(paths)} tracked paths and {len(FIXTURES)} synthetic fixtures")


if __name__ == "__main__":
    main()
