# Build a self-contained Mini SCADA release directory.
#
# Output contains the server (embedded frontend, migrations and Chinese font),
# the scadactl maintenance command and a checksum manifest.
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
  $suffix = if ($GOOS -eq "windows") { ".exe" } else { "" }
  $serverName = "mini-scada-server$suffix"
  $ctlName = "mini-scada-scadactl$suffix"
  $exe = Join-Path $target $serverName
  $ctl = Join-Path $target $ctlName
  $env:GOOS = $GOOS
  $env:GOARCH = $GOARCH
  try {
    go build -trimpath -o $exe ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw "服务端 Go 构建失败" }
    go build -trimpath -o $ctl ./cmd/scadactl
    if ($LASTEXITCODE -ne 0) { throw "scadactl Go 构建失败" }
  }
  finally { Remove-Item Env:GOOS -ErrorAction SilentlyContinue; Remove-Item Env:GOARCH -ErrorAction SilentlyContinue }
  $hash = (Get-FileHash -Algorithm SHA256 $exe).Hash.ToLowerInvariant()
  $webIndex = (Get-FileHash -Algorithm SHA256 "web/dist/index.html").Hash.ToLowerInvariant()
  $fontHash = (Get-FileHash -Algorithm SHA256 "internal/mgp/render/fonts/NotoSansSC-VF.ttf").Hash.ToLowerInvariant()
  $commit = (git rev-parse HEAD 2>$null)
  if (-not $commit) { $commit = "unknown" }
  $goVersion = (& go version)
  # 本地候选的随包文件；许可证复核或分发签署不由此脚本完成。
  $support = [ordered]@{
    "README.md" = "README.md"
    "LICENSE" = "LICENSE"
    "OFL.txt" = "internal/mgp/render/fonts/OFL.txt"
    "THIRD-PARTY-LICENSES.md" = "docs/third-party-licenses.md"
  }
  if (-not (Test-Path -LiteralPath $support["THIRD-PARTY-LICENSES.md"] -PathType Leaf)) {
    throw "docs/third-party-licenses.md 缺失：先运行 python scripts/license_report.py"
  }
  foreach ($entry in $support.GetEnumerator()) {
    Copy-Item -LiteralPath $entry.Value -Destination (Join-Path $target $entry.Key) -Force
  }
  # 完整列出随包载荷；清单本身不是自身的摘要项。
  $files = foreach ($fileName in (@($serverName, $ctlName) + @($support.Keys))) {
    $file = Join-Path $target $fileName
    [ordered]@{
      path = $fileName
      size = (Get-Item -LiteralPath $file).Length
      sha256 = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash.ToLowerInvariant()
    }
  }
  $manifest = [ordered]@{
    name = $name
    version = $Version
    goos = $GOOS
    goarch = $GOARCH
    commit = $commit
    go = $goVersion
    builtAt = (Get-Date).ToUniversalTime().ToString("o")
    files = @($files)
    embedded = [ordered]@{
      webIndexSha256 = $webIndex
      fontSha256 = $fontHash
      fontLicense = "SIL OFL 1.1"
      migrations = $true
      mgpLanguageTables = $false
    }
    runtimeDependencies = @()
    notes = "单文件服务另附 scadactl。服务运行不需要 Python、Docker 或 Node；data 目录在首次启动时创建。此目录不是安装器或分发签核。"
  }
  $manifest | ConvertTo-Json -Depth 6 | Set-Content -Encoding UTF8 (Join-Path $target "release-manifest.json")
  "release=$target"
  "sizeMB=" + [math]::Round((Get-Item $exe).Length / 1MB, 2)
  "sha256=$hash"
} finally { Pop-Location }
