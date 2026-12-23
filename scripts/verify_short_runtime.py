"""Run bounded local regressions. No external device configuration is required."""
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]


def run(label, command, *, cwd=ROOT, required=(), **settings):
    print(f"RUN {label}", flush=True)
    env = os.environ.copy()
    env.pop("SCADA_VERIFICATION_BINARY", None)
    env.update(settings)
    result = subprocess.run(command, cwd=cwd, env=env, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, text=True, encoding="utf-8",
                            errors="replace", timeout=300)
    missing = [name for name in required if f"--- PASS: {name} (" not in result.stdout]
    if result.returncode or missing:
        print(result.stdout[-3500:], file=sys.stderr)
        raise SystemExit(f"FAILED {label} exit={result.returncode} missing={missing}")
    for line in result.stdout.splitlines():
        if any(key in line for key in ("fault/control p95=", "collector-to-websocket", "blocked rows=")):
            print(line.strip())
    print(f"PASS {label}", flush=True)


def check(package, names, **settings):
    tests = names.split()
    run(package, ["go", "test", "-count=1", "-timeout=3m", "-v", "./internal/" + package,
                  "-run", "^(" + "|".join(tests) + ")$"], required=tests, **settings)


if __name__ == "__main__":
    for variant in ("poll", "subscribe"):
        check("collector", "TestMixedProtocolIsolation", MINISCADA_MIXED_SMOKE="short",
              MINISCADA_MIXED_VARIANT=variant, MINISCADA_MIXED_POINTS="500", MINISCADA_MIXED_LINKS="5")
    check("historian", "TestBackoffAfterDrain TestQueueRetainsWholeBatchOnPartialWrite TestKillRestartPreservesPersistedSamples")
    check("alarm", "TestDispatcherStormKeepsActiveIdentityAndBreaksPendingContinuity TestDispatcherBackoffResetsPerObservation")
    check("transport", "TestRuntime3000StreamSmoke TestSampleContractAlarmBurstDuringHistoryBacklog "
          "TestSampleContractProcessExit TestSampleContractContinuesWhileHistoryUnavailable",
          MINISCADA_RUNTIME_STREAM_SMOKE="1", MINISCADA_RUNTIME_STREAM_DURATION="12s")
    check("assets/lifecycle", "TestLifecycleLockReleasedOnProcessCrash")
    run("restore", [sys.executable, "-B", "scripts/verify_backup_process.py"])
    check("importer", "TestMGPSymbolRejectsConflictingSourcePaths TestMGPSymbolIdentityRequiresExactUnambiguousSource "
          "TestConfirmedMappingsCommitAtomically TestMappingRevokeAndTamperSafety")
    run("mapping UI", ["node", "node_modules/vitest/vitest.mjs", "run", "tests/importCandidatesMapping.test.mjs"],
        cwd=ROOT / "web")
    print("PASS short local checks")
