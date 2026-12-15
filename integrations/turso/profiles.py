"""Optional parameter sweep on Linux. No production database or weakened sync."""
from pathlib import Path
import sys
from compare import run

if __name__ == "__main__":
    if not sys.platform.startswith("linux") or len(sys.argv) != 2:
        raise SystemExit("Linux: python3 profiles.py /path/to/test-binary")
    binary = str(Path(sys.argv[1]).resolve(strict=True))
    groups = {
        "turso-mvcc": ["default", "cp8", "cp16", "cp32", "cp64", "cp128", "cp256", "gc256"],
        "turso": ["default", "cache16m", "temp_memory"],
    }
    for engine, configs in groups.items():
        for rep in range(3):
            seq = configs[rep:] + configs[:rep]
            if rep == 1:
                seq.reverse()
            for order, config in enumerate(seq, 1):
                run(binary, engine, rep + 1, order, config)
