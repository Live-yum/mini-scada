#requires -Version 5.1
[CmdletBinding()]
param(
    [ValidateSet('check','1h','8h','24h','8h+24h')]
    [string]$Mode = 'check',
    [string]$Binary,
    [string]$OutputRoot = (Join-Path $env:LOCALAPPDATA 'MiniSCADA-Rehearsals')
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$web = Join-Path $root 'web'
$previewHash = 'aba5c7a31c106ab8e5032dddd34e2d2077eb969d046db6441e2e44595166eacc'
if (!$Binary) {
    $Binary = Join-Path (Split-Path -Parent $root) '_verify\20261223-memory\mini-scada-memory-windows-amd64\mini-scada-server.exe'
    if ((Get-FileHash -LiteralPath $Binary).Hash -ne $previewHash) { throw 'Preview hash mismatch. Check the artifact.' }
}
$Binary = (Resolve-Path -LiteralPath $Binary).Path
$hash = (Get-FileHash -LiteralPath $Binary).Hash
$Mode = $Mode.ToLowerInvariant()
$node = (Get-Command node.exe -CommandType Application | Select-Object -First 1).Source
if ($env:NVM_HOME -and (Test-Path -LiteralPath "$env:NVM_HOME\v24.19.0\node.exe")) {
    $node = "$env:NVM_HOME\v24.19.0\node.exe"
}
$python = (Get-Command python.exe -CommandType Application | Select-Object -First 1).Source
$frozen = $null
$nodeVersion = & $node -p 'process.versions.node'
if ($LASTEXITCODE -ne 0 -or [int]($nodeVersion.Split('.')[0]) -lt 22) { throw 'Use Node 24.' }
& $python -c 'import sys; sys.exit(sys.version_info < (3,11))'
if ($LASTEXITCODE -ne 0) { throw 'Use Python 3.11 or newer.' }
$spec = 'runtime-3000-browser-rehearsal.spec.ts'
$files = @('package.json','package-lock.json','e2e/global-setup.ts','e2e/global-teardown.ts',
           'e2e/playwright.config.ts','e2e/helpers/runtime.ts','e2e/helpers/runtimeWindowLatency.ts',"e2e/specs/$spec")
$packages = @('@playwright/test','playwright','playwright-core')
foreach ($file in $files + @('node_modules/@playwright/test/cli.js')) {
    if (!(Test-Path -LiteralPath (Join-Path $web $file))) { throw "Missing $file. Check the project and run npm ci in web." }
}
$OutputRoot = [IO.Path]::GetFullPath($OutputRoot)
[IO.Directory]::CreateDirectory($OutputRoot) | Out-Null
$mutex = [Threading.Mutex]::new($false, 'Local\MiniScadaBrowserEndurance')
try { $owned = $mutex.WaitOne(0) } catch [Threading.AbandonedMutexException] { $owned = $true }
if (!$owned) { throw 'Another rehearsal is already running in this session.' }

function Invoke-RehearsalCase([string]$Name, [int]$Seconds) {
    $env:SCADA_BROWSER_REHEARSAL_OUTPUT = Join-Path $run "$Name.json"
    if ($Seconds) {
        $env:SCADA_BROWSER_SOAK = $null
        $env:SCADA_BROWSER_REHEARSAL_SECONDS = "$Seconds"
    } else {
        $env:SCADA_BROWSER_SOAK = $duration
        $env:SCADA_BROWSER_REHEARSAL_SECONDS = $null
    }
    Write-Host "$(Get-Date -Format s) $duration $Name"
    & $node 'node_modules/@playwright/test/cli.js' test -c e2e/playwright.config.ts --project=chromium $spec --output "results-$Name" |
        Out-File -FilePath "$private/$Name.log" -Encoding utf8
    if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $env:SCADA_BROWSER_REHEARSAL_OUTPUT)) {
        throw "Incomplete $Name. Inspect $private/$Name.log"
    }
}

try {
    $env:SCADA_BROWSER_REHEARSAL = '1'
    $env:PLAYWRIGHT_INCLUDE_EDGE = $null
    $env:PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH = $null
    $env:SCADA_TEST_LOGIN = $null
    foreach ($duration in ($Mode -split '\+')) {
        $run = Join-Path $OutputRoot ("{0}-{1}-{2}" -f (Get-Date -Format yyyyMMdd-HHmmss),$duration,[guid]::NewGuid().ToString('N').Substring(0,8))
        $private = Join-Path $run 'private'
        $work = Join-Path $private 'web'
        New-Item -ItemType Directory -Path $work -Force | Out-Null
        Write-Host "Run: $run"
        'RUNNING' | Set-Content "$run/status.txt" -Encoding ascii
        Push-Location $work
        try {
            $env:SCADA_VERIFICATION_BINARY = Join-Path $private 'server.exe'
            Copy-Item -LiteralPath $Binary -Destination $env:SCADA_VERIFICATION_BINARY
            if ((Get-FileHash $env:SCADA_VERIFICATION_BINARY).Hash -ne $hash) { throw 'Binary changed.' }
            $inputs = [ordered]@{}
            foreach ($file in $files) {
                $target = Join-Path $work $file
                [IO.Directory]::CreateDirectory((Split-Path -Parent $target)) | Out-Null
                Copy-Item -LiteralPath (Join-Path $web $file) -Destination $target
                $inputs[$file] = (Get-FileHash -LiteralPath $target).Hash
            }
            foreach ($pkg in $packages) {
                $target = Join-Path $work "node_modules/$pkg"
                [IO.Directory]::CreateDirectory((Split-Path -Parent $target)) | Out-Null
                Copy-Item -LiteralPath (Join-Path $web "node_modules/$pkg") -Destination $target -Recurse
                $inputs[$pkg] = (Get-FileHash -LiteralPath "$target/package.json").Hash
            }
            Copy-Item -LiteralPath "$PSScriptRoot/verify_runtime_endurance.py" -Destination $private
            $inputs['verifier'] = (Get-FileHash "$private/verify_runtime_endurance.py").Hash
            $fingerprint = $inputs | ConvertTo-Json -Compress
            if ($frozen -and $fingerprint -ne $frozen) { throw 'Test inputs changed between runs.' }
            $frozen = $fingerprint
            $info = [ordered]@{mode=$duration;started=(Get-Date -Format o);serverSha256=$hash;node=$nodeVersion;
                playwright=(Get-Content 'node_modules/playwright/package.json' -Raw | ConvertFrom-Json).version;
                platform=[Environment]::OSVersion.VersionString;cpu=$env:PROCESSOR_IDENTIFIER;inputs=$inputs}
            $info | ConvertTo-Json -Depth 4 | Set-Content "$run/environment.json" -Encoding utf8
            if ($duration -eq '1h') {
                foreach ($i in 1..3) { Invoke-RehearsalCase "recovery-$i" 30 }
                Invoke-RehearsalCase 'recovery-4' 120
            }
            Invoke-RehearsalCase 'soak' 0
            $summary = & $python -B "$private/verify_runtime_endurance.py" $duration "$run/soak.json"
            if ($LASTEXITCODE -ne 0) { throw 'Window verification failed.' }
            $summary | Set-Content "$run/verified.json" -Encoding ascii
            Write-Host $summary
            $verdict = 'PASS'
            $clockWindows = ($summary | ConvertFrom-Json).clockReviewWindows
            if ($clockWindows.Count -gt 0) {
                $verdict = 'REVIEW'
                Write-Warning ("Clock shift over 50 ms in windows " + ($clockWindows -join ', '))
            }
            if ($duration -ne 'check') {
                $trend = (Get-Content "$run/soak.json" -Raw | ConvertFrom-Json).stableWindowTrend
                foreach ($metric in 'heapBytes','domNodes','listeners','canvases') {
                    $before = $trend.$metric.before
                    $after = $trend.$metric.after
                    if ($after -gt 1.10 * $before) {
                        $verdict = 'REVIEW'
                        Write-Warning ('{0}: {1} -> {2} (+{3:F2}%, threshold 10%). See soak.json / stableWindowTrend.' -f $metric,$before,$after,(100.0 * ($after - $before) / $before))
                    }
                }
            }
            $verdict | Set-Content "$run/status.txt" -Encoding ascii
            Write-Host "$duration $verdict"
        } catch {
            $failure = $_
            'FAILED' | Set-Content "$run/status.txt" -Encoding ascii
            if (Test-Path -LiteralPath "$run/soak.json.progress.jsonl") {
                try {
                    $partial = & $python -B "$private/verify_runtime_endurance.py" $duration "$run/soak.json" --partial
                    if ($LASTEXITCODE -eq 0) {
                        $partial | Set-Content "$run/incomplete.json" -Encoding ascii
                        Write-Warning $partial
                    }
                } catch { Write-Warning 'Could not read partial progress. Original failure follows.' }
            }
            throw $failure
        } finally { Pop-Location }
        if ($verdict -eq 'REVIEW') {
            if ($Mode -eq '8h+24h' -and $duration -eq '8h') {
                Write-Warning '24h did not start. After review, use -Mode 24h for a separate run.'
            }
            exit 2
        }
    }
} finally {
    $mutex.ReleaseMutex()
    $mutex.Dispose()
}
