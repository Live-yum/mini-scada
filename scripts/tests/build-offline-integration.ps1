# Exercise orchestration in a disposable copy using fake go/node/npm tools.
# This test does not compile the project or run an npm build.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$realScript = Join-Path $PSScriptRoot '..\build-offline.ps1'
$tokens = $null; $parseErrors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($realScript, [ref]$tokens, [ref]$parseErrors)
if ($parseErrors.Count) { throw '构建脚本无法解析。' }
foreach ($name in @('Write-NewFile','Assert-NoReparseAncestry','Remove-OwnedStage')) {
    $fn = $ast.FindAll({ param($node) $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name }, $true)
    if ($fn.Count -ne 1) { throw "缺少函数 $name" }
    Invoke-Expression $fn[0].Extent.Text
}
function Assert-True([bool]$Value, [string]$Message) { if (-not $Value) { throw $Message } }
if (-not $IsWindows) { throw '此隔离验证需要 Windows 命令包装器。' }

$base = [System.IO.Path]::GetTempPath()
$root = Join-Path $base ('mini-scada-offline-' + [guid]::NewGuid().ToString('N'))
$owner = [guid]::NewGuid().ToString('N')
New-Item -ItemType Directory -Path $root -ErrorAction Stop | Out-Null
Write-NewFile (Join-Path $root '.build-owner') $owner
$oldPath = $env:PATH; $oldTemp = $env:TEMP; $oldTmp = $env:TMP
$oldFail = [Environment]::GetEnvironmentVariable('MINISCADA_OFFLINE_STUB_FAIL', 'Process')
$oldGo = [Environment]::GetEnvironmentVariable('MINISCADA_OFFLINE_STUB_GO', 'Process')
$oldNode = [Environment]::GetEnvironmentVariable('MINISCADA_OFFLINE_STUB_NODE', 'Process')
try {
    $repo = Join-Path $root 'repo'; $bin = Join-Path $root 'bin'
    foreach ($dir in @($repo, $bin, (Join-Path $repo 'scripts'), (Join-Path $repo 'web'), (Join-Path $repo 'web\src'), (Join-Path $repo 'cmd'), (Join-Path $repo 'drivers'), (Join-Path $repo 'internal'), (Join-Path $repo 'migrations'))) { New-Item -ItemType Directory -Path $dir -ErrorAction Stop | Out-Null }
    Copy-Item -LiteralPath $realScript -Destination (Join-Path $repo 'scripts\build-offline.ps1')
    foreach ($name in @('go.mod','go.sum')) { [System.IO.File]::WriteAllText((Join-Path $repo $name), 'test') }
    foreach ($name in @('package.json','package-lock.json','tsconfig.json','vite.config.ts','index.html','embed.go')) { [System.IO.File]::WriteAllText((Join-Path $repo "web\$name"), 'test') }
    $stub = @'
$Tool=$args[0]; $Arguments=@($args | Select-Object -Skip 1)
$ErrorActionPreference='Stop'
if ($Tool -eq 'go') {
    if ($Arguments[0] -eq 'env') { if ($env:MINISCADA_OFFLINE_STUB_GO) { $env:MINISCADA_OFFLINE_STUB_GO } else { 'go1.27.5' }; exit 0 }
    if ($env:GOPROXY -ne 'off' -or $env:GOSUMDB -ne 'off' -or $env:GOTOOLCHAIN -ne 'local') { exit 8 }
    if ($Arguments[0] -eq 'mod') { exit 0 }
    if ($Arguments[0] -eq 'build') {
        $index=[Array]::IndexOf($Arguments, '-o')
        if ($index -lt 0 -or -not $env:GOOS -or -not $env:GOARCH) { exit 9 }
        [System.IO.File]::WriteAllText($Arguments[$index+1], "$env:GOOS/$env:GOARCH/$($Arguments[-1])")
        exit 0
    }
}
if ($Tool -eq 'node') { if ($Arguments[0] -eq '--version') { if ($env:MINISCADA_OFFLINE_STUB_NODE) { $env:MINISCADA_OFFLINE_STUB_NODE } else { 'v24.24.0' } }; exit 0 }
if ($Tool -eq 'npm') {
    if ($Arguments[0] -eq '--version') { '11.21.3'; exit 0 }
    if ($env:MINISCADA_OFFLINE_STUB_FAIL -eq '1') { exit 7 }
    if ($env:npm_config_offline -ne 'true' -or $env:npm_config_ignore_scripts -ne 'true' -or $Arguments -notcontains '--offline' -or $Arguments -notcontains '--ignore-scripts') { exit 10 }
    foreach ($file in @('node_modules/vue-tsc/bin/vue-tsc.js','node_modules/vite/bin/vite.js')) {
        $path=Join-Path (Get-Location).Path $file
        [System.IO.Directory]::CreateDirectory([System.IO.Path]::GetDirectoryName($path)) | Out-Null
        [System.IO.File]::WriteAllText($path, '')
    }
    exit 0
}
exit 11
'@
    [System.IO.File]::WriteAllText((Join-Path $bin 'tool-stub.ps1'), $stub)
    $pwsh = (Get-Command pwsh -ErrorAction Stop).Source
    foreach ($tool in @('go','node','npm')) {
        $wrapper = "@echo off`r`n`"$pwsh`" -NoProfile -File `"%~dp0tool-stub.ps1`" $tool %*`r`nexit /b %errorlevel%`r`n"
        [System.IO.File]::WriteAllText((Join-Path $bin "$tool.cmd"), $wrapper)
    }
    $env:PATH = "$bin$([System.IO.Path]::PathSeparator)$oldPath"; $env:TEMP=$root; $env:TMP=$root
    [Environment]::SetEnvironmentVariable('MINISCADA_OFFLINE_STUB_FAIL', $null, 'Process')
    $script = Join-Path $repo 'scripts\build-offline.ps1'; $out = Join-Path $root 'out'
    $env:MINISCADA_OFFLINE_STUB_GO = 'go1.27.4'
    $badGo = Join-Path $root 'old-go'
    & $pwsh -NoProfile -File $script -OutputDirectory $badGo *> (Join-Path $root 'old-go.log')
    Assert-True (($LASTEXITCODE -ne 0) -and -not (Test-Path -LiteralPath $badGo)) '不支持的 Go 补丁版本未在输出前被拒绝。'
    Assert-True ((Get-Content -LiteralPath (Join-Path $root 'old-go.log') -Raw) -match '需要本机 Go 1\.27\.5') '旧 Go 未报告预期原因。'
    [Environment]::SetEnvironmentVariable('MINISCADA_OFFLINE_STUB_GO', $null, 'Process')
    $env:MINISCADA_OFFLINE_STUB_NODE = 'v22.11.0'
    $badNode = Join-Path $root 'old-node'
    & $pwsh -NoProfile -File $script -OutputDirectory $badNode *> (Join-Path $root 'old-node.log')
    Assert-True (($LASTEXITCODE -ne 0) -and -not (Test-Path -LiteralPath $badNode)) '不支持的 Node 版本未在输出前被拒绝。'
    Assert-True ((Get-Content -LiteralPath (Join-Path $root 'old-node.log') -Raw) -match '需要受前端工具支持的 Node.js') '旧 Node 未报告预期原因。'
    [Environment]::SetEnvironmentVariable('MINISCADA_OFFLINE_STUB_NODE', $null, 'Process')
    & $pwsh -NoProfile -File $script -OutputDirectory $out *> (Join-Path $root 'success.log')
    if ($LASTEXITCODE -ne 0) { throw "模拟离线构建未成功：$(Get-Content -LiteralPath (Join-Path $root 'success.log') -Raw)" }
    Assert-True (-not (Test-Path -LiteralPath (Join-Path $out 'BUILD_INCOMPLETE.txt'))) '成功输出仍有不完整标记。'
    $manifest = Get-Content -LiteralPath (Join-Path $out 'manifest.json') -Raw | ConvertFrom-Json
    $expectedPaths = @(
        'windows-amd64/mini-scada.exe', 'windows-amd64/mini-scada-scadactl.exe',
        'linux-amd64/mini-scada', 'linux-amd64/mini-scada-scadactl',
        'linux-arm64/mini-scada', 'linux-arm64/mini-scada-scadactl'
    )
    Assert-True ($manifest.files.Count -eq $expectedPaths.Count) '三个目标各两个程序，清单数量不正确。'
    $actualPaths = @($manifest.files | ForEach-Object { $_.path } | Sort-Object)
    Assert-True (($actualPaths -join '|') -ceq (($expectedPaths | Sort-Object) -join '|')) '编译清单路径、架构或重复项错误。'
    Assert-True (@($manifest.files | Where-Object { $_.status -cne 'compiled_not_runtime_tested' }).Count -eq 0) '模拟编译不得标成原生运行。'
    foreach ($entry in $manifest.files) {
        $file = Join-Path $out $entry.path
        Assert-True (Test-Path -LiteralPath $file -PathType Leaf) '结果清单中的文件缺失。'
        Assert-True ((Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash.ToLowerInvariant() -eq $entry.sha256) '结果摘要不匹配。'
    }
    $original = Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $out 'manifest.json')
    & $pwsh -NoProfile -File $script -OutputDirectory $out *> (Join-Path $root 'existing.log')
    Assert-True ($LASTEXITCODE -ne 0) '已有输出目录未被拒绝。'
    Assert-True ((Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $out 'manifest.json')).Hash -eq $original.Hash) '已有输出目录被更改。'
    $env:MINISCADA_OFFLINE_STUB_FAIL='1'; $failed = Join-Path $root 'failed'
    & $pwsh -NoProfile -File $script -OutputDirectory $failed *> (Join-Path $root 'failure.log')
    Assert-True ($LASTEXITCODE -ne 0) '模拟失败没有向调用方报告错误。'
    Assert-True (Test-Path -LiteralPath (Join-Path $failed 'BUILD_INCOMPLETE.txt')) '失败输出没有保留不完整标记。'
    Write-Host '离线构建脚本隔离流程检查通过（模拟工具；未执行实际编译或 npm build）。'
} finally {
    $env:PATH=$oldPath; $env:TEMP=$oldTemp; $env:TMP=$oldTmp
    [Environment]::SetEnvironmentVariable('MINISCADA_OFFLINE_STUB_FAIL', $oldFail, 'Process')
    [Environment]::SetEnvironmentVariable('MINISCADA_OFFLINE_STUB_GO', $oldGo, 'Process')
    [Environment]::SetEnvironmentVariable('MINISCADA_OFFLINE_STUB_NODE', $oldNode, 'Process')
    Remove-OwnedStage -Stage $root -TempBase $base -OwnerToken $owner -Owned $true
}
