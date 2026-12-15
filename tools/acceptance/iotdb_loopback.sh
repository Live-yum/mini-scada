#!/usr/bin/env bash
# Only the ephemeral, hosted GitHub job may create/stop a disposable database.
set -euo pipefail
[ "${GITHUB_ACTIONS:-}" = true ] && [ "${RUNNER_ENVIRONMENT:-}" = github-hosted ] || exit 2
[ "$(uname -m)" = x86_64 ] || exit 2
[[ "$GITHUB_RUN_ID" =~ ^[0-9]+$ && "$GITHUB_RUN_ATTEMPT" =~ ^[0-9]+$ ]] || exit 2
unset MINISCADA_TEST_IOTDB_PORT MINISCADA_TEST_IOTDB_CONTAINER
unset MINISCADA_IOTDB_HOST MINISCADA_IOTDB_USER MINISCADA_IOTDB_PASSWORD
ref=apache/iotdb@sha256:5ace0f3eceff892dd349d02288224c966f3fdeb11d08c4f575b642a110b82338
image=sha256:483b07bf270383bdd9bca864b402e65d842e20cf18892caca106adc3e31b6a42
docker pull --platform linux/amd64 "$ref"
[ "$(docker image inspect --format '{{.Id}}' "$ref")" = "$image" ]
project="ms015-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}-$(cat /proc/sys/kernel/random/uuid)"
compose=(docker compose -p "$project" -f deploy/compose/iotdb.compose.yaml)
export MINISCADA_IOTDB_PORT=28967
[ "$("${compose[@]}" config --images)" = "$image" ]
[ -z "$("${compose[@]}" ps --all -q)" ]
# No host volume mounts. The runner and the newly created project are disposable.
trap '"${compose[@]}" down' EXIT
"${compose[@]}" up -d --no-build --pull never iotdb
container=$("${compose[@]}" ps -q iotdb)
[[ "$container" =~ ^[0-9a-f]{64}$ ]]
assert_owned() {
  [ "$("${compose[@]}" ps -q iotdb)" = "$container" ]
  [ "$(docker inspect --format '{{.Image}}' "$container")" = "$image" ]
  [ "$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' "$container")" = "$project" ]
  [ "$(docker port "$container" 6667/tcp)" = "127.0.0.1:$MINISCADA_IOTDB_PORT" ]
}
assert_owned
export MINISCADA_TEST_IOTDB_PORT="$MINISCADA_IOTDB_PORT"
out="$RUNNER_TEMP/iotdb-loopback"
mkdir -p "$out"
printf 'checkout=%s\nmanifest=%s\nimage=%s\n' "$(git rev-parse HEAD)" "$ref" "$image" > "$out/context.txt"
# A skipped, missing or renamed test must not turn a run green.
check() {
  local group=$1 pkg=$2
  shift 2
  local names re test_name
  names=$(IFS='|';echo "$*")
  re="^($names)$"
  go test -count=1 -p 1 -timeout 5m -v "$pkg" -run "$re" | tee "$out/$group.log"
  for test_name in "$@"; do
    grep -Fq -- "--- PASS: $test_name (" "$out/$group.log"
  done
  if grep -Eq '^[[:space:]]*--- (SKIP|FAIL):' "$out/$group.log"; then exit 1; fi
}
check ready ./internal/historian TestIoTDBLoopbackReady
check historian ./internal/historian \
  TestIoTDBUnknownResultRetryIsIdempotent TestOutboxReplaysAfterIoTDBRecovery \
  TestIoTDBSchemaConfirmationsAreReusedOnRealLoopback TestIoTDBAlignedBatchCandidateAndProperRetryOnLoopback \
  TestIoTDBIntegration TestIoTDBAllTypesAndBoundaries TestIoTDBTTLStatus
check transport ./internal/transport \
  TestHistoryEndToEndIoTDB TestOPCUAIoTDBPublishedHistory TestSampleContractAcrossRuntimeAlarmsAndIoTDB
# Independent marker, blocked local writer, then a real unknown-result retry.
assert_owned
SCADA_CONTRACT_PIXELS=1 SCADA_TEST_OWNED_BURST=1 check alarm-burst ./internal/transport TestSampleContractAlarmBurstWithIoTDB
grep -Fq 'remote burst verified: keys=2048 attempted=2548 accepted=2048 csv=2048 aggregateGood=2048' "$out/alarm-burst.log"
grep -Fq 'verified fetch boundaries: 1023 1024 1025 2047 2048 10000 1' "$out/alarm-burst.log"
grep -Fq 'replay=2048 retry=500 alarmTransitions=32' "$out/alarm-burst.log"
# A separate test process exits inside the writer after remote acceptance.
# A fresh client must see the earlier value before replaying either row.
SCADA_CONTRACT_PIXELS=1 check process-exit ./internal/transport TestSampleContractProcessExitWithIoTDB
for marker in 'browser pixel for Good/12 verified in child' \
              'fresh IoTDB session read 13 after process exit, before retry' \
              'retry: two same-ms rows, final value 14, rows and bytes reconciled' \
              'backlog through watermark=0' \
              'browser pixel for Good/2 verified' \
              'abrupt process exit before SQLite acknowledgement'; do
  grep -Fq -- "$marker" "$out/process-exit.log"
done
# Do not interrupt an external server or an unknown running service. The Go
# fixture requests two state changes using fixed markers in this fresh job.
await_marker() {
  local control="$1" fixture="$2" marker="$3"
  for ((attempt=0;attempt<900;attempt++)); do
    if [ -f "$control/$marker" ]; then return 0; fi
    if ! kill -0 "$fixture" 2>/dev/null; then
      echo "live contract exited before $marker" >&2
      return 1
    fi
    sleep 0.2
  done
  echo "timeout waiting for live contract: $marker" >&2
  return 1
}
assert_stopped() {
  [ "$("${compose[@]}" ps --all -q iotdb)" = "$container" ]
  [ "$(docker inspect --format '{{.Image}}' "$container")" = "$image" ]
  [ "$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' "$container")" = "$project" ]
  [ "$(docker inspect --format '{{.State.Status}}' "$container")" = exited ]
}
controlled_recovery() {
  local variant="$1" test_name="$2" marker_dir="$3"
  local control="$out/$marker_dir" fixture
  mkdir -m 700 "$control"
  assert_owned
  SCADA_CONTRACT_PIXELS=1 MINISCADA_TEST_IOTDB_CONTROL="$control" check "$variant" ./internal/transport "$test_name" &
  fixture=$!
  await_marker "$control" "$fixture" pause
  assert_owned
  docker stop --time 45 "$container" >/dev/null
  assert_stopped
  touch "$control/offline"
  await_marker "$control" "$fixture" resume
  assert_stopped
  docker start "$container" >/dev/null
  assert_owned
  check "$variant-writable" ./internal/historian TestIoTDBLoopbackReady
  touch "$control/writable"
  wait "$fixture"
  assert_owned
}

controlled_recovery live-restart TestSampleContractDuringIoTDBRestart control
for marker in 'two HTTP sessions acknowledged the live activation' \
              'browser pixel for Good/12 verified' \
              'fresh collector, alarm dispatcher, historian and SQLite handle recovered' \
              'retry: two same-ms rows, final value 14, rows and bytes reconciled' \
              'backlog through watermark=0' \
              'browser pixel for Good/2 verified'; do
  grep -Fq -- "$marker" "$out/live-restart.log"
done

controlled_recovery live-process TestSampleContractProcessExitAfterIoTDBOutage control-process
for marker in 'browser pixel for Good/12 verified in child' \
              'child verified live sensor and alarm progress during the real outage' \
              'fresh IoTDB session read 13 after process exit, before retry' \
              'retry: two same-ms rows, final value 14, rows and bytes reconciled' \
              'backlog through watermark=0' \
              'browser pixel for Good/2 verified' \
              'abrupt process exit before SQLite acknowledgement'; do
  grep -Fq -- "$marker" "$out/live-process.log"
done

assert_owned
for round in 1 2 3; do
  assert_owned
  MINISCADA_TEST_IOTDB_CONTAINER="$container" check "restore-$round" ./internal/historian TestIoTDBContainerStopRestoreDuringWrites
  assert_owned
done
printf 'Readiness, 7 historian, 3 transport, 1 process exit, 1 live restart, 1 unified outage/process exit and 3 stop/restore passes verified.\n' | tee "$out/result.txt"
