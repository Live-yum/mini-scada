"""Run the loopback recovery drill and publish only whitelisted synthetic evidence."""
import json
import os
from pathlib import Path
import platform
import sys

import backup_restore_drill as drill


def require(ok, stage):
    if not ok:
        raise RuntimeError(stage)


def receipt(outcome):
    require(outcome["synthetic"] is True and outcome["status"] == "passed", "outcome")
    stages = [s["step"] for s in outcome["steps"]]
    require(stages == ["build", "prepared", "stopped", "archived", "tampered", "restored", "verified"],
            "missing or reordered stage")
    checks = outcome["checks"]
    exits = [checks["server_exit_before_backup"], checks["server_exit_after_restore"]]
    require(all(type(n) is int and n == 0 for n in exits), "unverified server shutdown")
    require(checks["verify"]["exit"] == 0 and checks["restore_into_existing_rejected"] is True,
            "archive verification")
    for name in ("dbByteFlip", "missingConfigDb", "truncatedArchive"):
        rejection = checks["tampered"][name]
        require(rejection["refused"] is True and rejection["partialConfigDb"] is False, name)
    require(checks["tampered"]["verifyRejected"] is True, "modified archive verification")
    restored = checks["restored"]
    require((restored["integrity"], restored["points"], restored["publishedScreens"]) == ("ok", 1, 1),
            "database integrity or coverage")
    require(checks["after_restore"] == {"login": True, "points": 1, "published": 1, "runtimeScene": 200, "contentMatched": True},
            "login and runtime")
    suffix = ".exe" if os.name == "nt" else ""
    binaries = {name: drill.sha256_file(Path(drill.bin_dir) / (name + suffix))
                for name in ("server", "scadactl")}
    return {"scope": "temporary-loopback-process", "synthetic": True, "os": platform.system(),
            "arch": platform.machine(), "shutdown": "CTRL_BREAK" if os.name == "nt" else "SIGINT",
            "beforeAndAfterExit": exits, "stages": stages, "archiveRejects": 3,
            "login": True, "runtimeScene": 200, "binarySha256": binaries}


def run(build_program=drill.build):
    # A hosted Windows job may have redirected pipes and no console. The
    # child must share a console for CTRL_BREAK, but use its own process group.
    allocated = False
    if os.name == "nt":
        import ctypes
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        if not kernel.GetConsoleCP():
            require(kernel.AllocConsole(), "test console unavailable")
            allocated = True
    try:
        result = receipt(drill.main(build_program=build_program))
        if os.name == "nt":
            from verify_windows_native_mgp import verify_native_windows_mgp
            result["nativeWindowsMGP"] = verify_native_windows_mgp()
        return result
    finally:
        if allocated:
            kernel.FreeConsole()


if __name__ == "__main__":
    try:
        print(json.dumps(run(), sort_keys=True))
    except Exception as error:
        # Do not output service responses, logs, archives, paths or the database.
        stages = [step["step"] for step in drill.results["steps"]]
        print(json.dumps({"completed": stages, "failure": type(error).__name__}), file=sys.stderr)
        sys.exit(1)
