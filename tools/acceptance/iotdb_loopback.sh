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
for round in 1 2 3; do
  assert_owned
  MINISCADA_TEST_IOTDB_CONTAINER="$container" check "restore-$round" ./internal/historian TestIoTDBContainerStopRestoreDuringWrites
  assert_owned
done
printf 'Readiness, 7 historian, 3 transport and 3 stop/restore passes verified.\n' | tee "$out/result.txt"
