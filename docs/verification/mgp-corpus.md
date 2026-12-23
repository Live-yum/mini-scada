# 本机 MGP 图纸验收

## 范围

2026 年 12 月 22 日在 Windows amd64 对本机授权目录只读扫描。按文件内容去重后共 120 份，包含原有 6 份。按原文件校验字节数和 SHA-256 后递归统计，见[汇总 JSON](workbench-20261221/mgp-coverage.json)。

| 原文件统计 | 初始 6 份 | 全量 120 份 |
| --- | ---: | ---: |
| 顶层图元 | 1,456 | 29,581 |
| 含组合子项的图元 | 4,693 | 75,261 |
| 图元类型 | 13 | 14 |
| 最大层级深度 | 4 | 4 |
| 带动态字段 | 952 | 19,688 |
| 带交互字段 | 394 | 8,849 |
| 隐藏图元 | 0 | 90 |
| 管道 | 0 | 3 |
| 带 APC 标记 | 0 | 1 |

特征可重叠。隐藏对象和组合子项也参与统计。外观模式会使用不同的场景结构，不能要求三种模式的输出对象数相同。只比较同一源文件、同一模式在不同流程的结果。原图动态与交互可能仅保留诊断，绑定候选仍需人工核实。不能根据统计推断原系统行为已经实现。

## 在 Windows 预览包上的功能结果

使用[同一预览包服务程序](workbench-20261221/README.md)。逐份核对 SHA-256、导入模式和对象数。串行服务端的 360 组全部通过，非法文件负向测试通过。每一组导入对象数与运行端回读一致。另在三份独立工作区运行 Chromium，各自启动临时服务，每种模式 120 组，全部通过。恢复后新草稿与最初导入场景相同，运行页仍提供修改后的发布版本。

| 模式 | 导入和运行对象合计 | 编辑验证 | 警告条数 | 导入 p95 | 运行画布首次可见 p95 | 刷新可见 p95 |
| --- | ---: | --- | ---: | ---: | ---: | ---: |
| 可编辑 | 82,279 | 修改原文字 120 次 | 107,139 | 6,793 ms | 471 ms | 393 ms |
| 外观 | 82,399 | 新增并改写文字 120 次 | 107,259 | 6,035 ms | 318 ms | 316 ms |
| 混合 | 82,399 | 修改原文字 120 次 | 107,259 | 7,112 ms | 402 ms | 386 ms |

耗时取浏览器各阶段的第 114 个有序值，测试时同机另有导入任务。画布可见只检查页面加载，未做原系统截图对照。外观模式仅验证新增内容可编辑。

120 份均有部分转换和未核对绑定提示，107 份含点位问题。每种模式各有 22,672 条候选记录和 5,456 条候选问题，跨模式重复计数，不能当作现场唯一测点数。已确认绑定为 0，运行数值接口全部成功且返回空列表。该结果验证了未确认候选没有自行接入实时数据。真实数据链路需完成映射和现场验证。

首次以四路请求直接争用暂存入口，360 组中 4 组完成，356 组收到 HTTP 429 IMPORT_BUSY。直接暂存入口只允许一份上传，拒绝发生在读取文件之前。验收工具现为四个任务共享一个上传名额，其他步骤可以并行，另记排队耗时。保留 `-workers 4 -burst` 复现争用，未放宽服务端限制。任何被拒绝的请求仍按失败计，工具不自动重发。

排队复验 360/360 通过，非法文件负向检查也通过。逐份对照串行报告，三种模式的对象数、运行图片数、候选数、诊断分类和发布警告数一致，未发现跨任务复用批次、画面、路径标识或发布版本。等待上传名额的 p95 为 9,317 毫秒，取得名额后的暂存 p95 为 3,517 毫秒，串行暂存 p95 为 4,640 毫秒。两轮同机负载不同，不能据此推断服务支持四路同时上传或性能提升。见[去标识汇总](workbench-20261221/mgp-comparison.json)。

## 本地复验

使用 PowerShell 7、Python 3.11+、Go 和已经执行 npm ci 并安装 Chromium 的 web 目录。准备可信本机服务程序，设置 MGP_ROOT 为原图目录，SCADA_VERIFICATION_BINARY 为程序绝对路径。每次使用新目录，勿并行运行共用同一 web/e2e 工作区的其他用例。原图、清单、详细日志和浏览器结果含工程信息，仅保存在受控本机目录。统计工具只用于可信本地图纸。以下命令从仓库根目录执行。

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$run = New-Item -ItemType Directory -Path (Join-Path $env:TEMP ([guid]::NewGuid().ToString()))
$inventory = Join-Path $run 'inventory.json'
$binary = (Resolve-Path -LiteralPath $env:SCADA_VERIFICATION_BINARY).Path
python web/e2e/tools/build-mgp-manifest.py $env:MGP_ROOT -o $inventory
go run ./tools/acceptance/mgpinventory $inventory
$files = Get-Content $inventory -Raw | ConvertFrom-Json
if ($files.Count -ne 120) { throw '核对全量样本数量' }
$inputs = foreach ($file in $files) {
  '-mgp'
  [IO.Path]::GetFullPath($file.path, $run.FullName)
}
go build -o "$run/mgpaccept.exe" ./tools/acceptance/mgpaccept
& "$run/mgpaccept.exe" -server $binary -workers 1 -out "$run/serial" @inputs
& "$run/mgpaccept.exe" -server $binary -workers 4 -out "$run/parallel" @inputs
$report = "$run/serial/windows-amd64.json"
python scripts/verify_mgp_matrix.py --binary $binary --report $report --inventory $inventory --parallel "$run/parallel/windows-amd64.json" > "$run/comparison.json"
```

同一图纸内部按顺序运行可编辑、外观、混合三种模式。串行和四路并发各自启动隔离服务。校验器要求负向测试通过，逐个检查暂存、报告、提交、发布、场景、数值的 HTTP 状态，并核对批次和画面标识隔离、候选、诊断及运行对象统计。单独用 `python -B scripts/test_verify_mgp_matrix.py` 检验校验器。

```powershell
$env:MGP_VERIFY_INVENTORY = $inventory
$env:MGP_VERIFY_REQUIRED = '1'
Push-Location web
try {
  foreach ($mode in 'editable','appearance','hybrid') {
    $env:MGP_VERIFY_MODE = $mode
    $env:MGP_VERIFY_EVIDENCE = "$run/matrix-$mode.jsonl"
    npm.cmd run e2e -- --project=chromium mgp-manifest-workflow.spec.ts --output "$run/results-$mode" *> "$run/browser-$mode.log"
  }
} finally {
  Pop-Location
  Remove-Item Env:MGP_VERIFY_INVENTORY, Env:MGP_VERIFY_REQUIRED, Env:MGP_VERIFY_MODE, Env:MGP_VERIFY_EVIDENCE -ErrorAction SilentlyContinue
}
python scripts/verify_mgp_matrix.py --binary $binary --report $report --runs $run > "$run/browser-summary.json"
```

浏览器用例核对原图哈希、导入模式、编辑后文字和对象计数、发布版本、刷新、恢复后的整份草稿与发布快照。使用真实浏览器操作编辑和保存，恢复及数据回读走本机 API。像素保真仍需原系统同版本、同视口、同数据状态下的独立截图，详见[视觉门禁](../../web/e2e/tools/MGP-FIDELITY.md)。
