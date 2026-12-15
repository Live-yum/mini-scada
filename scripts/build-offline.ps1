<#
.SYNOPSIS
  Build the Go programs and embedded web UI from already cached dependencies.
.DESCRIPTION
  All work happens in a new temporary directory. npm and Go are configured to
  refuse downloads; npm lifecycle scripts are disabled. The output directory
  must not exist and is never reused. Cross-compilation is not a runtime test.
#>
[CmdletBinding()]
param(
    [string]$OutputDirectory = ''
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Invoke-Checked {
    param([Parameter(Mandatory)][string]$Executable, [string[]]$Arguments = @())
    & $Executable @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Executable 退出码为 $LASTEXITCODE；请检查本地工具与离线缓存。" }
}

function Write-NewFile {
    param([string]$Path, [string]$Content)
    $stream = [System.IO.File]::Open($Path, [System.IO.FileMode]::CreateNew, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
    try {
        $writer = [System.IO.StreamWriter]::new($stream, [System.Text.UTF8Encoding]::new($false))
        try { $writer.Write($Content) } finally { $writer.Dispose() }
    } finally { $stream.Dispose() }
}

function Copy-NewFile {
    param([Parameter(Mandatory)][string]$Source, [Parameter(Mandatory)][string]$Destination)
    $inputStream = [System.IO.File]::Open($Source, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::Read)
    try {
        # CreateNew performs the existence check and creation in one operation.
        # A failure leaves the output directory marked incomplete.
        $outputStream = [System.IO.File]::Open($Destination, [System.IO.FileMode]::CreateNew, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
        try { $inputStream.CopyTo($outputStream); $outputStream.Flush($true) } finally { $outputStream.Dispose() }
    } finally { $inputStream.Dispose() }
}

function Assert-NoReparseAncestry {
    param([Parameter(Mandatory)][string]$Path)
    $current = [System.IO.Path]::GetFullPath($Path)
    while (-not [string]::IsNullOrEmpty($current)) {
        $item = Get-Item -Force -LiteralPath $current -ErrorAction Stop
        if (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) { throw '路径含重解析点，不能安全清理。' }
        $parent = Split-Path -Parent $current
        if ([string]::IsNullOrEmpty($parent) -or $parent -eq $current) { break }
        $current = $parent
    }
}

function Remove-OwnedStage {
    param([string]$Stage, [string]$TempBase, [string]$OwnerToken, [bool]$Owned)
    if ([string]::IsNullOrEmpty($Stage) -or -not (Test-Path -LiteralPath $Stage)) { return }
    if (-not $Owned) { Write-Warning "临时目录归属未确认，已保留：$Stage"; return }
    try {
        $resolvedStage = [System.IO.Path]::GetFullPath($Stage).TrimEnd([System.IO.Path]::DirectorySeparatorChar, [System.IO.Path]::AltDirectorySeparatorChar)
        $resolvedBase = [System.IO.Path]::GetFullPath($TempBase).TrimEnd([System.IO.Path]::DirectorySeparatorChar, [System.IO.Path]::AltDirectorySeparatorChar)
        $parent = [System.IO.Directory]::GetParent($resolvedStage).FullName.TrimEnd([System.IO.Path]::DirectorySeparatorChar, [System.IO.Path]::AltDirectorySeparatorChar)
        if (-not [string]::Equals($parent, $resolvedBase, [StringComparison]::OrdinalIgnoreCase) -or [System.IO.Path]::GetFileName($resolvedStage) -notmatch '^mini-scada-offline-[0-9a-f]{32}$') { throw '临时目录不在预期位置。' }
        Assert-NoReparseAncestry $resolvedStage
        $ownerPath = Join-Path $resolvedStage '.build-owner'
        Assert-NoReparseAncestry $ownerPath
        if ([System.IO.File]::ReadAllText($ownerPath) -cne $OwnerToken) { throw '临时目录归属标记不匹配。' }
        # Get-ChildItem does not follow directory symlinks without -FollowSymlink.
        # Refuse the whole cleanup if any link/junction is present. Delete each
        # verified item individually and remove directories only when empty.
        $items = @(Get-ChildItem -LiteralPath $resolvedStage -Force -Recurse -ErrorAction Stop)
        foreach ($item in $items) {
            if (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) { throw '临时目录包含重解析点。' }
        }
        $prefix = $resolvedStage + [System.IO.Path]::DirectorySeparatorChar
        foreach ($item in ($items | Sort-Object { $_.FullName.Length } -Descending)) {
            $path = [System.IO.Path]::GetFullPath($item.FullName)
            if ([string]::Equals($path, $ownerPath, [StringComparison]::OrdinalIgnoreCase)) { continue }
            if (-not $path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) { throw '清理目标超出临时目录。' }
            Assert-NoReparseAncestry $path
            if ($item.PSIsContainer) { [System.IO.Directory]::Delete($path, $false) } else { [System.IO.File]::Delete($path) }
        }
        Assert-NoReparseAncestry $ownerPath
        if ([System.IO.File]::ReadAllText($ownerPath) -cne $OwnerToken) { throw '临时目录归属标记发生变化。' }
        [System.IO.File]::Delete($ownerPath)
        [System.IO.Directory]::Delete($resolvedStage, $false)
    } catch {
        Write-Warning "临时目录未能安全清理，已保留剩余内容：$Stage（$($_.Exception.Message)）"
    }
}

$repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$go = (Get-Command go -ErrorAction Stop).Source
$node = (Get-Command node -ErrorAction Stop).Source
$npm = (Get-Command npm -ErrorAction Stop).Source
$names = @('GOPROXY','GOSUMDB','GOTOOLCHAIN','GOWORK','GOFLAGS','CGO_ENABLED','GOOS','GOARCH','npm_config_offline','npm_config_ignore_scripts','npm_config_audit','npm_config_fund','npm_config_update_notifier')
$saved = @{}
foreach ($name in $names) { $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
$stage = $null
$stageOwned = $false
$stageOwner = [guid]::NewGuid().ToString('N')
$output = $null
$outputOwned = $false
try {
    # No Go toolchain/module or npm registry download is permitted.
    $env:GOPROXY='off'; $env:GOSUMDB='off'; $env:GOTOOLCHAIN='local'; $env:GOWORK='off'; $env:GOFLAGS='-mod=readonly'; $env:CGO_ENABLED='0'
    $env:npm_config_offline='true'; $env:npm_config_ignore_scripts='true'; $env:npm_config_audit='false'; $env:npm_config_fund='false'; $env:npm_config_update_notifier='false'
    $env:GOOS=''; $env:GOARCH=''
    $goVersion = (& $go env GOVERSION).Trim()
    if ($LASTEXITCODE -ne 0 -or $goVersion -notmatch '^go(\d+)\.(\d+)(?:\.(\d+))?$') { throw '无法识别本机稳定版 Go 版本。' }
    $major=[int]$Matches[1]; $minor=[int]$Matches[2]; $patch=if ($Matches.ContainsKey(3)) {[int]$Matches[3]} else {0}
    if ([version]::new($major,$minor,$patch) -lt [version]'1.23.4') { throw '需要本机 Go 1.23.4 或更新版本；不会自动下载工具链。' }
    $nodeVersion = (& $node --version).Trim()
    if ($LASTEXITCODE -ne 0 -or $nodeVersion -notmatch '^v(\d+)\.(\d+)\.(\d+)
    $npmVersion = (& $npm --version).Trim()
    if ($LASTEXITCODE -ne 0 -or $npmVersion -notmatch '^\d+\.\d+\.\d+') { throw '无法识别 npm 版本。' }

    if ([string]::IsNullOrWhiteSpace($OutputDirectory)) {
        $artifactRoot = Join-Path $repoRoot 'artifacts'
        if (-not (Test-Path -LiteralPath $artifactRoot)) { New-Item -ItemType Directory -Path $artifactRoot -ErrorAction Stop | Out-Null }
        $OutputDirectory = Join-Path $artifactRoot ('offline-' + [DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8))
    }
    if (-not [System.IO.Path]::IsPathRooted($OutputDirectory)) { $OutputDirectory = Join-Path (Get-Location).Path $OutputDirectory }
    $output = [System.IO.Path]::GetFullPath($OutputDirectory)
    if (Test-Path -LiteralPath $output) { throw "输出目录已存在，不会覆盖：$output" }
    $outputParent = Split-Path -Parent $output
    if (-not (Test-Path -LiteralPath $outputParent -PathType Container)) { throw '输出目录的父目录必须已存在。' }
    New-Item -ItemType Directory -Path $output -ErrorAction Stop | Out-Null
    $outputOwned = $true
    Write-NewFile (Join-Path $output 'BUILD_INCOMPLETE.txt') "构建尚未完成；请勿使用此目录中的文件。`n"

    $tempBase = [System.IO.Path]::GetFullPath([System.IO.Path]::GetTempPath())
    $stage = Join-Path $tempBase ('mini-scada-offline-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage -ErrorAction Stop | Out-Null
    Write-NewFile (Join-Path $stage '.build-owner') $stageOwner
    $stageOwned = $true
    foreach ($name in @('go.mod','go.sum')) { Copy-Item -LiteralPath (Join-Path $repoRoot $name) -Destination (Join-Path $stage $name) }
    foreach ($name in @('cmd','drivers','internal','migrations')) { Copy-Item -LiteralPath (Join-Path $repoRoot $name) -Destination (Join-Path $stage $name) -Recurse }
    $stageWeb = Join-Path $stage 'web'
    New-Item -ItemType Directory -Path $stageWeb | Out-Null
    foreach ($name in @('package.json','package-lock.json','tsconfig.json','vite.config.ts','index.html','embed.go')) { Copy-Item -LiteralPath (Join-Path (Join-Path $repoRoot 'web') $name) -Destination (Join-Path $stageWeb $name) }
    foreach ($name in @('src','public')) {
        $source = Join-Path (Join-Path $repoRoot 'web') $name
        if (Test-Path -LiteralPath $source) { Copy-Item -LiteralPath $source -Destination (Join-Path $stageWeb $name) -Recurse }
    }

    Write-Host "离线构建：$goVersion、Node $nodeVersion、npm $npmVersion"
    Push-Location $stageWeb
    try {
        Write-Host '从本地 npm 缓存安装锁定依赖（禁用生命周期脚本）...'
        Invoke-Checked $npm @('ci','--offline','--ignore-scripts','--no-audit','--no-fund')
        $tsc = Join-Path $stageWeb 'node_modules/vue-tsc/bin/vue-tsc.js'
        $vite = Join-Path $stageWeb 'node_modules/vite/bin/vite.js'
        if (-not (Test-Path -LiteralPath $tsc -PathType Leaf) -or -not (Test-Path -LiteralPath $vite -PathType Leaf)) { throw '前端依赖不完整，缺少 vue-tsc 或 Vite。' }
        Invoke-Checked $node @($tsc,'--noEmit')
        Invoke-Checked $node @($vite,'build')
    } finally { Pop-Location }

    $targets = @(@{OS='windows';Arch='amd64'},@{OS='linux';Arch='amd64'},@{OS='linux';Arch='arm64'})
    $programs = @(@{Command='server';Name='mini-scada'},@{Command='scadactl';Name='mini-scada-scadactl'})
    $files = [System.Collections.Generic.List[object]]::new()
    Push-Location $stage
    try {
        Write-Host '校验已有 Go 模块缓存...'
        Invoke-Checked $go @('mod','verify')
        foreach ($target in $targets) {
            $env:GOOS=$target.OS; $env:GOARCH=$target.Arch
            $targetName="$($target.OS)-$($target.Arch)"
            $targetDir=Join-Path $output $targetName
            New-Item -ItemType Directory -Path $targetDir -ErrorAction Stop | Out-Null
            $stageTarget=Join-Path $stage ("binary-" + $targetName)
            New-Item -ItemType Directory -Path $stageTarget -ErrorAction Stop | Out-Null
            foreach ($program in $programs) {
                $fileName=$program.Name; if ($target.OS -eq 'windows') { $fileName += '.exe' }
                $binary=Join-Path $targetDir $fileName
                $stagedBinary=Join-Path $stageTarget $fileName
                Write-Host "编译 $targetName / $($program.Command)..."
                Invoke-Checked $go @('build','-trimpath','-buildvcs=false','-o',$stagedBinary,"./cmd/$($program.Command)")
                Copy-NewFile -Source $stagedBinary -Destination $binary
                $digest=(Get-FileHash -Algorithm SHA256 -LiteralPath $binary).Hash.ToLowerInvariant()
                $files.Add([ordered]@{path="$targetName/$fileName";sha256=$digest;os=$target.OS;arch=$target.Arch;status='compiled_not_runtime_tested'})
            }
        }
    } finally { Pop-Location }

    $lines = foreach ($item in $files) { "$($item.sha256)  $($item.path)" }
    Write-NewFile (Join-Path $output 'SHA256SUMS') (($lines -join "`n") + "`n")
    $manifest=[ordered]@{format=1;createdUtc=[DateTime]::UtcNow.ToString('o');goVersion=$goVersion;nodeVersion=$nodeVersion;npmVersion=$npmVersion;network='go and npm offline; npm lifecycle scripts disabled';platformStatus='compiled only; no runtime or hardware acceptance';files=@($files)}
    Write-NewFile (Join-Path $output 'manifest.json') (($manifest | ConvertTo-Json -Depth 6) + "`n")
    Remove-Item -LiteralPath (Join-Path $output 'BUILD_INCOMPLETE.txt') -ErrorAction Stop
    Write-Host "构建完成：$output"
    Write-Host '所有平台仅完成编译；Linux/ARM 和真实硬件仍需分别实机验证。MGP 转换镜像与 IoTDB 不包含在这些产物中。'
} catch {
    Write-Error $_ -ErrorAction Continue
    if ($outputOwned -and $output -and (Test-Path -LiteralPath $output)) { Write-Warning "不完整输出已保留：$output" }
    exit 1
} finally {
    foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process') }
    if ($stage) { Remove-OwnedStage -Stage $stage -TempBase $tempBase -OwnerToken $stageOwner -Owned $stageOwned }
}
) { throw '无法识别本机稳定版 Node.js。' }
    $nodeMajor = [int]$Matches[1]; $nodeMinor = [int]$Matches[2]
    if (-not (($nodeMajor -eq 22 -and $nodeMinor -ge 12) -or $nodeMajor -eq 24 -or $nodeMajor -ge 26)) { throw '需要受前端工具支持的 Node.js：22.12+、24.x 或 26+；不会自动下载。' }
    $npmVersion = (& $npm --version).Trim()
    if ($LASTEXITCODE -ne 0 -or $npmVersion -notmatch '^\d+\.\d+\.\d+') { throw '无法识别 npm 版本。' }

    if ([string]::IsNullOrWhiteSpace($OutputDirectory)) {
        $artifactRoot = Join-Path $repoRoot 'artifacts'
        if (-not (Test-Path -LiteralPath $artifactRoot)) { New-Item -ItemType Directory -Path $artifactRoot -ErrorAction Stop | Out-Null }
        $OutputDirectory = Join-Path $artifactRoot ('offline-' + [DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8))
    }
    if (-not [System.IO.Path]::IsPathRooted($OutputDirectory)) { $OutputDirectory = Join-Path (Get-Location).Path $OutputDirectory }
    $output = [System.IO.Path]::GetFullPath($OutputDirectory)
    if (Test-Path -LiteralPath $output) { throw "输出目录已存在，不会覆盖：$output" }
    $outputParent = Split-Path -Parent $output
    if (-not (Test-Path -LiteralPath $outputParent -PathType Container)) { throw '输出目录的父目录必须已存在。' }
    New-Item -ItemType Directory -Path $output -ErrorAction Stop | Out-Null
    $outputOwned = $true
    Write-NewFile (Join-Path $output 'BUILD_INCOMPLETE.txt') "构建尚未完成；请勿使用此目录中的文件。`n"

    $tempBase = [System.IO.Path]::GetFullPath([System.IO.Path]::GetTempPath())
    $stage = Join-Path $tempBase ('mini-scada-offline-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $stage -ErrorAction Stop | Out-Null
    Write-NewFile (Join-Path $stage '.build-owner') $stageOwner
    $stageOwned = $true
    foreach ($name in @('go.mod','go.sum')) { Copy-Item -LiteralPath (Join-Path $repoRoot $name) -Destination (Join-Path $stage $name) }
    foreach ($name in @('cmd','drivers','internal','migrations')) { Copy-Item -LiteralPath (Join-Path $repoRoot $name) -Destination (Join-Path $stage $name) -Recurse }
    $stageWeb = Join-Path $stage 'web'
    New-Item -ItemType Directory -Path $stageWeb | Out-Null
    foreach ($name in @('package.json','package-lock.json','tsconfig.json','vite.config.ts','index.html','embed.go')) { Copy-Item -LiteralPath (Join-Path (Join-Path $repoRoot 'web') $name) -Destination (Join-Path $stageWeb $name) }
    foreach ($name in @('src','public')) {
        $source = Join-Path (Join-Path $repoRoot 'web') $name
        if (Test-Path -LiteralPath $source) { Copy-Item -LiteralPath $source -Destination (Join-Path $stageWeb $name) -Recurse }
    }

    Write-Host "离线构建：$goVersion、Node $nodeVersion、npm $npmVersion"
    Push-Location $stageWeb
    try {
        Write-Host '从本地 npm 缓存安装锁定依赖（禁用生命周期脚本）...'
        Invoke-Checked $npm @('ci','--offline','--ignore-scripts','--no-audit','--no-fund')
        $tsc = Join-Path $stageWeb 'node_modules/vue-tsc/bin/vue-tsc.js'
        $vite = Join-Path $stageWeb 'node_modules/vite/bin/vite.js'
        if (-not (Test-Path -LiteralPath $tsc -PathType Leaf) -or -not (Test-Path -LiteralPath $vite -PathType Leaf)) { throw '前端依赖不完整，缺少 vue-tsc 或 Vite。' }
        Invoke-Checked $node @($tsc,'--noEmit')
        Invoke-Checked $node @($vite,'build')
    } finally { Pop-Location }

    $targets = @(@{OS='windows';Arch='amd64'},@{OS='linux';Arch='amd64'},@{OS='linux';Arch='arm64'})
    $programs = @(@{Command='server';Name='mini-scada'},@{Command='scadactl';Name='mini-scada-scadactl'})
    $files = [System.Collections.Generic.List[object]]::new()
    Push-Location $stage
    try {
        Write-Host '校验已有 Go 模块缓存...'
        Invoke-Checked $go @('mod','verify')
        foreach ($target in $targets) {
            $env:GOOS=$target.OS; $env:GOARCH=$target.Arch
            $targetName="$($target.OS)-$($target.Arch)"
            $targetDir=Join-Path $output $targetName
            New-Item -ItemType Directory -Path $targetDir -ErrorAction Stop | Out-Null
            $stageTarget=Join-Path $stage ("binary-" + $targetName)
            New-Item -ItemType Directory -Path $stageTarget -ErrorAction Stop | Out-Null
            foreach ($program in $programs) {
                $fileName=$program.Name; if ($target.OS -eq 'windows') { $fileName += '.exe' }
                $binary=Join-Path $targetDir $fileName
                $stagedBinary=Join-Path $stageTarget $fileName
                Write-Host "编译 $targetName / $($program.Command)..."
                Invoke-Checked $go @('build','-trimpath','-buildvcs=false','-o',$stagedBinary,"./cmd/$($program.Command)")
                Copy-NewFile -Source $stagedBinary -Destination $binary
                $digest=(Get-FileHash -Algorithm SHA256 -LiteralPath $binary).Hash.ToLowerInvariant()
                $files.Add([ordered]@{path="$targetName/$fileName";sha256=$digest;os=$target.OS;arch=$target.Arch;status='compiled_not_runtime_tested'})
            }
        }
    } finally { Pop-Location }

    $lines = foreach ($item in $files) { "$($item.sha256)  $($item.path)" }
    Write-NewFile (Join-Path $output 'SHA256SUMS') (($lines -join "`n") + "`n")
    $manifest=[ordered]@{format=1;createdUtc=[DateTime]::UtcNow.ToString('o');goVersion=$goVersion;nodeVersion=$nodeVersion;npmVersion=$npmVersion;network='go and npm offline; npm lifecycle scripts disabled';platformStatus='compiled only; no runtime or hardware acceptance';files=@($files)}
    Write-NewFile (Join-Path $output 'manifest.json') (($manifest | ConvertTo-Json -Depth 6) + "`n")
    Remove-Item -LiteralPath (Join-Path $output 'BUILD_INCOMPLETE.txt') -ErrorAction Stop
    Write-Host "构建完成：$output"
    Write-Host '所有平台仅完成编译；Linux/ARM 和真实硬件仍需分别实机验证。MGP 转换镜像与 IoTDB 不包含在这些产物中。'
} catch {
    Write-Error $_ -ErrorAction Continue
    if ($outputOwned -and $output -and (Test-Path -LiteralPath $output)) { Write-Warning "不完整输出已保留：$output" }
    exit 1
} finally {
    foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process') }
    if ($stage) { Remove-OwnedStage -Stage $stage -TempBase $tempBase -OwnerToken $stageOwner -Owned $stageOwned }
}
