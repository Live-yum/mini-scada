param(
    [string]$Repo = (Split-Path -Parent $PSScriptRoot),
    [string]$Dest = ""
)
# Native tools write progress to stderr; keep going and check exit codes explicitly.
$ErrorActionPreference = "Continue"
if (-not $Dest) {
    $Dest = Join-Path $env:TEMP ("miniscada-regression-" + (Get-Random))
}
New-Item -ItemType Directory -Force -Path $Dest | Out-Null
# Exclude absolute build/runtime directories only. Do NOT exclude generic names
# like "data": converter/src/mgp_extract/data contains required language tables.
$excluded = @(
    (Join-Path $Repo ".git"),
    (Join-Path $Repo "node_modules"),
    (Join-Path $Repo "web\node_modules"),
    (Join-Path $Repo "dist"),
    (Join-Path $Repo "web\dist"),
    (Join-Path $Repo "data"),
    (Join-Path $Repo ".tmp"),
    (Join-Path $Repo "converter\.venv")
)
$copy = @("robocopy", $Repo, $Dest, "/E", "/XD") + $excluded + @("/XF", "*.log")
& $copy[0] $copy[1..($copy.Length - 1)] | Out-Null
$tmp = Join-Path $Dest ".tmp\esbuild"
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
$oldTmp, $oldTemp = $env:TMP, $env:TEMP
$env:TMP = $tmp
$env:TEMP = $tmp
$results = [ordered]@{ copy = $Dest }
try {
    Push-Location (Join-Path $Dest "web")
    npm ci --offline --no-audit --no-fund 2>&1 | Select-Object -Last 1 | ForEach-Object { $results["npm_ci"] = $_ }
    $results["npm_ci_exit"] = $LASTEXITCODE
    npm run build 2>&1 | Select-Object -Last 1 | ForEach-Object { $results["build"] = $_ }
    $results["build_exit"] = $LASTEXITCODE
    node --test 2>&1 | Select-String -Pattern "^# (tests|pass|fail)" | ForEach-Object { $results["node_" + $_.Line.Split(" ")[1]] = $_.Line.Split(" ")[2] }
    Pop-Location

    Push-Location $Dest
    go vet ./... 2>&1 | Out-Null
    $results["vet_exit"] = $LASTEXITCODE
    go test ./... 2>&1 | Select-String -Pattern "FAIL|^ok" | ForEach-Object { $results["go_test"] = "$($results['go_test']);$($_.Line)" }
    $results["test_exit"] = $LASTEXITCODE
    go test -race ./... 2>&1 | Select-String -Pattern "FAIL|^ok" | ForEach-Object { $results["go_race"] = "$($results['go_race']);$($_.Line)" }
    $results["race_exit"] = $LASTEXITCODE
    Pop-Location

    Push-Location $Dest
    $env:PYTHONPATH = Join-Path $Dest "converter\src"
    $env:PYTHONIOENCODING = "utf-8"
    python -m pytest converter/tests -q 2>&1 | Select-Object -Last 1 | ForEach-Object { $results["converter"] = $_ }
    $results["converter_exit"] = $LASTEXITCODE
    Pop-Location
}
finally {
    $env:TMP = $oldTmp
    $env:TEMP = $oldTemp
}
$results | ConvertTo-Json -Depth 4
if ($results["npm_ci_exit"] -ne 0 -or $results["build_exit"] -ne 0 -or $results["test_exit"] -ne 0 -or $results["race_exit"] -ne 0 -or $results["converter_exit"] -ne 0) {
    exit 1
}
exit 0
