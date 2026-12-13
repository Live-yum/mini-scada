# Build a self-contained Mini SCADA release directory.
#
# Output contains a single server executable (frontend, migrations, MGP language
# tables and the OFL Chinese font are all embedded) plus a checksum manifest.
# The legacy Python/Docker converter fallback has been removed; the packaged server
# does not need them at runtime.
param(
  [string]$OutDir = ".tmp/release",
  [string]$Version = (Get-Date -Format "yyyyMMdd"),
  [string]$GOOS = "windows",
  [string]$GOARCH = "amd64",
  [switch]$SkipWeb
)
$ErrorActionPreference = "Stop"
$repo = Split-Path -Parent $PSScriptRoot
Push-Location $repo
try {
  if (-not $SkipWeb) {
    if (-not (Test-Path "web/node_modules")) { throw "web/node_modules 缺失：先安装前端依赖（npm ci --offline）" }
    Push-Location web
    try { npm run build:prod; if ($LASTEXITCODE -ne 0) { throw "前端生产构建失败" } } finally { Pop-Location }
  }
  if (-not (Test-Path "web/dist/index.html")) { throw "web/dist 未构建：先运行 npm run build:prod" }
  $name = "mini-scada-$Version-$GOOS-$GOARCH"
  $target = Join-Path $OutDir $name
  Remove-Item -Recurse -Force $target -ErrorAction SilentlyContinue
  New-Item -ItemType Directory -Force -Path $target | Out-Null
  $exe = Join-Path $target "mini-scada-server.exe"
  if ($GOOS -ne "windows") { $exe = Join-Path $target "mini-scada-server" }
  $env:GOOS = $GOOS
  $env:GOARCH = $GOARCH
  try { go build -trimpath -o $exe ./cmd/server; if ($LASTEXITCODE -ne 0) { throw "Go 构建失败" } }
  finally { Remove-Item Env:GOOS -ErrorAction SilentlyContinue; Remove-Item Env:GOARCH -ErrorAction SilentlyContinue }
  $hash = (Get-FileHash -Algorithm SHA256 $exe).Hash.ToLowerInvariant()
  $webIndex = (Get-FileHash -Algorithm SHA256 "web/dist/index.html").Hash.ToLowerInvariant()
  $fontHash = (Get-FileHash -Algorithm SHA256 "internal/mgp/render/fonts/NotoSansSC-VF.ttf").Hash.ToLowerInvariant()
  $commit = (git rev-parse HEAD 2>$null)
  if (-not $commit) { $commit = "unknown" }
  $goVersion = (& go version)
  # 字体与第三方许可证随运行包分发（计划：发布包携带字体和第三方许可证）。
  Copy-Item README.md (Join-Path $target "README.md") -Force
  Copy-Item "LICENSE" (Join-Path $target "LICENSE") -Force
  Copy-Item "internal/mgp/render/fonts/OFL.txt" (Join-Path $target "OFL.txt") -Force
  if (Test-Path "docs/third-party-licenses.md") {
    Copy-Item "docs/third-party-licenses.md" (Join-Path $target "THIRD-PARTY-LICENSES.md") -Force
  } else {
    throw "docs/third-party-licenses.md 缺失：先运行 python scripts/license_report.py"
  }
  $manifest = [ordered]@{
    name = $name
    version = $Version
    goos = $GOOS
    goarch = $GOARCH
    commit = $commit
    go = $goVersion
    builtAt = (Get-Date).ToUniversalTime().ToString("o")
    files = @(
      [ordered]@{ path = (Split-Path -Leaf $exe); size = (Get-Item $exe).Length; sha256 = $hash }
      [ordered]@{ path = "README.md"; size = (Get-Item (Join-Path $target "README.md")).Length; sha256 = (Get-FileHash -Algorithm SHA256 (Join-Path $target "README.md")).Hash.ToLowerInvariant() }
      [ordered]@{ path = "OFL.txt"; size = (Get-Item (Join-Path $target "OFL.txt")).Length; sha256 = (Get-FileHash -Algorithm SHA256 (Join-Path $target "OFL.txt")).Hash.ToLowerInvariant() }
      [ordered]@{ path = "THIRD-PARTY-LICENSES.md"; size = (Get-Item (Join-Path $target "THIRD-PARTY-LICENSES.md")).Length; sha256 = (Get-FileHash -Algorithm SHA256 (Join-Path $target "THIRD-PARTY-LICENSES.md")).Hash.ToLowerInvariant() }
    )
    embedded = [ordered]@{
      webIndexSha256 = $webIndex
      fontSha256 = $fontHash
      fontLicense = "SIL OFL 1.1"
      migrations = $true
      mgpLanguageTables = $false
    }
    runtimeDependencies = @()
    notes = "单文件服务；运行时不需要 Python、Docker 或 Node。data 目录在首次启动时创建。"
  }
  $manifest | ConvertTo-Json -Depth 6 | Set-Content -Encoding UTF8 (Join-Path $target "release-manifest.json")
  "release=$target"
  "sizeMB=" + [math]::Round((Get-Item $exe).Length / 1MB, 2)
  "sha256=$hash"
} finally { Pop-Location }
