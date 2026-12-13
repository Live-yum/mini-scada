# Mini SCADA 本地质量门禁（Windows PowerShell）
# 用法：
#   .\scripts\check.ps1              # Go 静态+单元测试、前端类型检查+测试+生产构建
#   .\scripts\check.ps1 -Fast        # 跳过 go test ./... 全量，只跑核心包与前端目标测试（Vitest）
#   .\scripts\check.ps1 -Race        # 额外跑 collector/transport/drivers 的 -race
#   .\scripts\check.ps1 -Bench       # 额外跑实时管线/缓存 benchmark 与前端渲染基线
# 规则：任一步骤失败立即退出并返回非零，不掩盖失败。
param(
  [switch]$Fast,
  [switch]$Race
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

function Invoke-Step {
  param([string]$Name, [scriptblock]$Action)
  Write-Host ""
  Write-Host "== $Name ==" -ForegroundColor Cyan
  & $Action
  if ($LASTEXITCODE -ne 0) {
    throw "$Name 失败（exit=$LASTEXITCODE）"
  }
}

function Assert-LastExit {
  param([string]$Name)
  if ($LASTEXITCODE -ne 0) { throw "$Name 失败（exit=$LASTEXITCODE）" }
}

Write-Host "仓库：$root"
Write-Host ("Go：" + (& go version))
Write-Host ("Node：" + (& node --version))

Invoke-Step 'gofmt（改动文件）' {
  $changed = git diff --name-only --diff-filter=ACMR -- '*.go'
  if ($changed) {
    $unformatted = & gofmt -l $changed
    if ($unformatted) {
      Write-Host "以下文件未格式化：" -ForegroundColor Yellow
      $unformatted
      throw 'gofmt 检查失败'
    }
  } else {
    Write-Host '没有改动的 Go 文件。'
  }
}
Assert-LastExit 'gofmt'

Invoke-Step 'go vet' { & go vet ./... }
Assert-LastExit 'go vet'

if ($Fast) {
  Invoke-Step 'go test（核心包）' {
    & go test -count=1 ./internal/collector ./internal/transport ./internal/storage ./internal/historian
  }
} else {
  Invoke-Step 'go test（全量）' { & go test -count=1 ./... }
}
Assert-LastExit 'go test'

if ($Race) {
  Invoke-Step 'go test -race（采集/传输/驱动）' {
    & go test -race -count=1 ./internal/collector ./internal/transport ./drivers/...
  }
  Assert-LastExit 'go test -race'
}

# 前端：依赖缺失时先安装（CI 与干净环境均适用）。
Set-Location (Join-Path $root 'web')
if (-not (Test-Path 'node_modules')) {
  Invoke-Step 'npm ci' { & npm ci }
  Assert-LastExit 'npm ci'
}

Invoke-Step 'npm run typecheck' { & npm run typecheck }
Assert-LastExit 'npm run typecheck'

if ($Fast) {
  Invoke-Step 'node --test（运行态相关）' {
    & node --test tests/runtimePolling.test.mjs tests/realtimeStreamSafety.test.mjs
  }
} else {
  Invoke-Step 'vitest（全量）' { & npm test }
}
Assert-LastExit 'vitest'

Invoke-Step 'npm run build:prod' { & npm run build:prod }
Assert-LastExit 'npm run build:prod'

Write-Host ""
Write-Host '全部检查通过。' -ForegroundColor Green
