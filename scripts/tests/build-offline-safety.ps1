# Targeted safety checks for the production helpers, without running a build.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$source = Join-Path $PSScriptRoot '..\build-offline.ps1'
$tokens = $null; $parseErrors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$parseErrors)
if ($parseErrors.Count) { throw '构建脚本无法解析。' }
foreach ($name in @('Write-NewFile','Copy-NewFile','Assert-NoReparseAncestry','Remove-OwnedStage')) {
    $fn = $ast.FindAll({ param($node) $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name }, $true)
    if ($fn.Count -ne 1) { throw "缺少函数 $name" }
    Invoke-Expression $fn[0].Extent.Text
}
function Assert-True([bool]$Value, [string]$Message) { if (-not $Value) { throw $Message } }

$base = Join-Path ([System.IO.Path]::GetTempPath()) ('mini-scada-safety-test-' + [guid]::NewGuid().ToString('N'))
[System.IO.Directory]::CreateDirectory($base) | Out-Null
$stage = Join-Path $base ('mini-scada-offline-' + [guid]::NewGuid().ToString('N'))
$other = Join-Path $base 'outside'
$owner = [guid]::NewGuid().ToString('N')
try {
    New-Item -ItemType Directory -Path $stage -ErrorAction Stop | Out-Null
    Write-NewFile (Join-Path $stage '.build-owner') $owner
    New-Item -ItemType Directory -Path (Join-Path $stage 'nested') -ErrorAction Stop | Out-Null
    $sourceFile = Join-Path $stage 'nested\source.bin'
    $existing = Join-Path $stage 'nested\existing.bin'
    $created = Join-Path $stage 'nested\created.bin'
    [System.IO.File]::WriteAllText($sourceFile, 'new-content')
    [System.IO.File]::WriteAllText($existing, 'existing-content')
    $refused = $false
    try { Copy-NewFile -Source $sourceFile -Destination $existing } catch { $refused = $true }
    Assert-True $refused '独占复制没有拒绝已有目标。'
    Assert-True ([System.IO.File]::ReadAllText($existing) -eq 'existing-content') '已有文件被覆盖。'
    Copy-NewFile -Source $sourceFile -Destination $created
    Assert-True ([System.IO.File]::ReadAllText($created) -eq 'new-content') '新文件复制失败。'

    Remove-OwnedStage -Stage $stage -TempBase $base -OwnerToken $owner -Owned $false
    Assert-True (Test-Path -LiteralPath $existing) '未确认归属时错误删除了目录。'
    Remove-OwnedStage -Stage $stage -TempBase $base -OwnerToken 'wrong-token' -Owned $true
    Assert-True (Test-Path -LiteralPath $existing) '归属标记不匹配时错误删除了目录。'

    if ($IsWindows) {
        New-Item -ItemType Directory -Path $other -ErrorAction Stop | Out-Null
        $outsideFile = Join-Path $other 'keep.txt'
        [System.IO.File]::WriteAllText($outsideFile, 'do-not-delete')
        $link = Join-Path $stage 'junction'
        New-Item -ItemType Junction -Path $link -Target $other -ErrorAction Stop | Out-Null
        Remove-OwnedStage -Stage $stage -TempBase $base -OwnerToken $owner -Owned $true
        Assert-True (Test-Path -LiteralPath $existing) '包含重解析点时错误清理了工作区。'
        Assert-True ([System.IO.File]::ReadAllText($outsideFile) -eq 'do-not-delete') '重解析点目标被修改。'
        # This removes the junction itself, without traversing its target.
        [System.IO.Directory]::Delete($link, $false)
        [System.IO.File]::Delete($outsideFile)
        [System.IO.Directory]::Delete($other, $false)
    }

    Remove-OwnedStage -Stage $stage -TempBase $base -OwnerToken $owner -Owned $true
    Assert-True (-not (Test-Path -LiteralPath $stage)) '安全工作区未清理。'
    Write-Host '离线构建定向安全检查通过。'
} finally {
    # Never recursively delete a failed or unexpected test workspace.
    if (Test-Path -LiteralPath $base) {
        try { [System.IO.Directory]::Delete($base, $false) } catch { Write-Warning "测试目录未清空，已保留：$base" }
    }
}
