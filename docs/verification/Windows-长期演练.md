# Mini SCADA 长期演练手册 · Windows

内存修复预览版，2026-12-23。建议先用 **90 秒自检** 确认环境。正式安排连续运行时，在同一台专用电脑上预留至少 34 小时，选择 **8h+24h**。脚本会先完成独立的 8 小时测试，通过自动检查后再启动新的 24 小时测试。每轮有独立服务、数据目录、运行编号和报告。1 小时试跑可单独安排。

本轮验证十个隔离 Chromium 页面，每页 300 个仿真点，每秒更新一次。脚本只连接本机回环地址，自动建立临时数据库和测试账号。**不需要登录现场系统、启动现有服务、提供口令或打开真实 MGP 文件。** 结果覆盖仿真运行、画面刷新、断线和恢复。真实设备、报警风暴、历史数据库、原图像素对照及生产上线签署需另行验收。

### 本轮变化

脚本默认选择 12 月 23 日修复版，服务 SHA-256 为 `aba5c7a31c106ab8e5032dddd34e2d2077eb969d046db6441e2e44595166eacc`。旧版报告仅供比较。先看[内存和校时诊断](runtime-memory-20261223.md)。只有 8h 和 24h 都在新版本上完成才能作为同版复验。

每窗记录 `heapBytesByPage` 和 `clockShiftMs`。前者是十页各自的 JS 堆，后者是十页中最大的相邻消息时钟偏移变化。浏览器在消息到达时把服务端时间转换到单调时钟，避免系统校时持续影响后续测量。超过 50 毫秒的窗口会列入 `clockReviewWindows` 供人工检查。这是测量质量提醒，现场时延目标另定。旧版缺少该字段，无法自动识别历史校时。

### 旧版已完成的本机验证

| 项目 | 结果 |
| --- | --- |
| [工作台与组态](workbench-20261221/README.md) | 839 项前端测试、50 项 Chromium 工作台用例、6 项 Edge 用例、12 组运行基线通过。完整回归中曾超时的图纸已通过专项复验。 |
| [MGP 导入和运行](mgp-corpus.md) | 120 份原图 × 3 种模式。串行、四任务排队、浏览器各 360 组通过。四任务共享一个暂存上传名额，直接并发上传的压力测试中有 356 次限流。 |
| 现场数据边界 | 每种模式有 22,672 条候选绑定待核对，均未确认，运行数值为空。验收时用仿真点验证实时通路。 |
| 长档 | 2026-12-22 的 8h 已完成，完整性通过，堆内存增长触发 REVIEW。24h 未自动启动。 |

### 2026-12-22 的 8 小时复核

本机结果目录为 `%LOCALAPPDATA%\MiniSCADA-Rehearsals\20261222-092159-8h-ea1f563e`。服务程序哈希与预览版一致。独立校验器复核通过，480 个窗口均有 10 页在线，覆盖 3,000 点，累计绘制 86,331,631 次。页面错误、坏质量、异常点、无效时钟及溢出均为零。全程 p95、p99、最大延迟上界分别为 140、147、880 毫秒，最慢窗口 p95 上界为 144 毫秒。停采、重启、断网、联网四步分别为 192、174、154、232 毫秒。

唯一触发项为十页合计 JS 堆使用量。第 2–6 窗与第 475–479 窗的中位数从 83.86 MiB 升至 134.12 MiB，增长 59.94%。相同区间的 DOM 节点、监听器和画布中位数分别保持 650、860 和 10。

| 小时 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| JS 堆中位数（MiB） | 90.37 | 97.79 | 101.75 | 110.10 | 118.00 | 119.88 | 135.26 | 134.75 |
| 窗口 p95 最大值（毫秒） | 144 | 143 | 143 | 142 | 143 | 143 | 143 | 143 |

**保留 REVIEW。** 最后两小时大致持平，之前出现多次上升。当前数据无法区分应用保留对象、浏览器缓存与自动垃圾回收时机。下方默认程序已更新，重新验收请从新版本的 8h 开始。对比同一轮内各小时中位数和低点，尤其关注第 8 小时后是否继续抬升。若持续上升，在独立诊断中对比回收后的每页堆和进程内存，正式计时中勿强制回收。即使 24h 通过，也保留本轮复核项。

## 1　开始前

- 使用普通用户打开 PowerShell，接通电源。确认整段时间不会自动睡眠、休眠、重启、注销或回收会话。脚本不会修改电源策略。让运行窗口一直开着。
- 关闭其他压测、构建和大量导入任务。确认本机磁盘和内存充足，先观察短测的占用。不要在长测中升级依赖、切换代码或替换程序。
- 本机已有 Node 24.19.0、Python、Playwright 和 Chromium。脚本优先使用本机 NVM 的 v24.19.0，随后使用 PATH。Python 要求 3.11 或以上。使用已打包的程序时无需 Go。
- 默认程序在项目上级的 `_verify\20261223-memory\mini-scada-memory-windows-amd64\mini-scada-server.exe`。脚本校验该文件的预期 SHA-256 并复制到每轮专用目录。若文件缺失，先在原处解压同名 ZIP。保留项目和预览包的相对位置。

## 2　直接复制命令

每次新开 PowerShell 先执行以下两行。命令使用 Windows 自带 PowerShell 启动独立进程，执行策略参数只针对该进程。只运行已核对的本地脚本。

```powershell
# 请替换为本机仓库路径
Set-Location -LiteralPath 'C:\code\mini-scada'
$runner = '.\scripts\run_runtime_endurance.ps1'
```

**第一步，90 秒自检。** 启动和收尾另需时间。终端显示 `check PASS` 后再安排长测。

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File $runner -Mode check
$LASTEXITCODE
```

**第二步，选择一种运行方式。** 同一时间只执行一条。推荐在专用机器执行下面的连续计划。

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File $runner -Mode '8h+24h'
$LASTEXITCODE
```

如需分开安排，以下各行是独立选项。8 小时后人工审核再启动 24 小时时，分别使用最后两行。

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File $runner -Mode 1h
powershell.exe -NoProfile -ExecutionPolicy Bypass -File $runner -Mode 8h
powershell.exe -NoProfile -ExecutionPolicy Bypass -File $runner -Mode 24h
```

| 档位 | 正式计时 | 应有窗口 | 附加步骤 |
| --- | ---: | ---: | --- |
| check | 90 秒 | 3 × 30 秒 | 启动与恢复自检 |
| 1h | 1 小时 | 60 × 60 秒 | 先独立跑 3 次 30 秒和 1 次 120 秒恢复测试 |
| 8h | 8 小时 | 480 × 60 秒 | 全部窗口结束后测试四步恢复 |
| 24h | 24 小时 | 1,440 × 60 秒 | 全部窗口结束后测试四步恢复 |

切换机器或版本时可追加 `-Binary 'D:\测试程序\mini-scada-server.exe'`，显式路径只校验源文件与副本一致，需自行核对可信版本。可追加 `-OutputRoot 'D:\SCADA演练'` 指定有写权限的本地结果目录。更换目录后下文的 `$base` 也需对应修改。

## 3　查看进度

另开 PowerShell，复制以下命令。每次重新执行都会定位到最新一轮。串行计划进入 24 小时后会出现新的目录。

```powershell
$base = Join-Path $env:LOCALAPPDATA 'MiniSCADA-Rehearsals'
Get-ChildItem -LiteralPath $base -Directory | Sort-Object Name -Descending | Select-Object -First 5 Name
$run = (Get-ChildItem -LiteralPath $base -Directory | Sort-Object Name -Descending | Select-Object -First 1).FullName
$run
Get-Content "$run\status.txt"
if (Test-Path "$run\soak.json.progress.jsonl") {
    Get-Content "$run\soak.json.progress.jsonl" -Tail 1 | ConvertFrom-Json |
        Select-Object number,elapsedMs,live,coverage,painted,pageErrors,overflow,latency
}
```

第一个完整窗口结束后才有进度文件。1h 还要先完成四轮短测。正常情况下 `number` 逐窗递增，`live` 为 10，`coverage` 为 3000，`painted` 持续增加。长时间不更新时检查启动终端和对应目录的 `private\soak.log`。单看 RUNNING 文件无法判断程序仍在运行。

## 4　判定标准

| 结果 | 含义与操作 |
| --- | --- |
| PASS，退出码 0 | 浏览器测试与独立报告校验通过，长档首末稳定期未触发超过 10% 的增长提醒。仍要人工检查持续增长、延迟、宿主状态与异常。串行计划必须有两个独立的 PASS。 |
| REVIEW，退出码 2 | 结构与功能通过，但至少一项稳定期中位数增长超过 10%，或检测到超过 50 毫秒的时钟跳变。先保留证据并排查，串行计划会暂停后续档位。 |
| FAILED 或其他非零退出码 | 启动、演练或报告校验失败。检查终端和私有日志。环境预检失败时可能尚无目录。 |
| RUNNING、缺文件或中断 | 证据尚不完整。不能认定通过，也不能拼接两个运行编号补时。 |

**自动检查的硬性要求**

1. 计时达到目标，窗口数精确，运行编号一致，窗口连续、无重复，经过时间严格递增。每个窗口十页在线，每页只有一个运行连接且有画布。每页必须覆盖全部 300 个点，合计 3,000 个。
2. 每窗至少 3,000 次有效像素观测，数量与累计绘制增量匹配。页面错误、非预期数据、无效时钟、延迟桶溢出均为零。窗口及全程满足 p95 ≤ p99 ≤ 最大值 ≤ 10,000 毫秒。这是探针记录上限，不能当作业务允许的延迟。
3. 窗口结束后逐页验证停采转占位、重新采集恢复颜色、浏览器离线转占位、重新联网恢复颜色。停采和重启各自的像素断言超时 15 秒。离线连接状态和占位各 15 秒，重新联网状态和像素各 20 秒。各项是分步超时，不能直接作为整段恢复耗时的阈值。
4. 长档排除首尾窗口，比较第 2–6 窗和倒数第 6 至倒数第 2 窗的五窗中位数，分别检查 JS 堆、DOM 节点、事件监听器和画布数。超过 10% 触发 REVIEW。持续单向增长即使不足 10% 也应人工复核，不据此单独判定泄漏。

**人工复核**　查看最慢窗口 p95、全程 p99、最大值、四步恢复耗时，检查坏质量、待处理、被更新样本替代的计数及其趋势。若有大幅波动、宿主睡眠或重启、持续增长或资源耗尽，记录现象并复查。没有现场约定的时延目标时，报告实测值，不签署性能达标。短测参考为同版 90 秒共 270,000 次绘制，最慢窗口 p95 上界 138 毫秒，仅供同环境比较。

## 5　复核和交接

在第 3 节的窗口执行。这里复核当前 `$run`，若要复核指定一轮，先将其绝对目录赋给 `$run`。

```powershell
$meta = Get-Content "$run\environment.json" -Raw | ConvertFrom-Json
$meta | Select-Object mode,started,serverSha256,node,playwright
python.exe -B "$run\private\verify_runtime_endurance.py" $meta.mode "$run\soak.json"
$LASTEXITCODE
$report = Get-Content "$run\soak.json" -Raw | ConvertFrom-Json
$report | Select-Object runId,measuredMs,painted,collectorToPixelP95UpperMs,collectorToPixelP99UpperMs,collectorToPixelMaxUpperMs,stopToPlaceholdersMs,restartToPixelsMs,browserOfflineToPlaceholdersMs,browserOnlineToPixelsMs,bad,superseded,pendingAtEnd
$report.stableWindowTrend | Format-List
```

独立校验器检查完整性，增长提醒由启动脚本另行判定。复核时保留每轮的 `environment.json`、`status.txt`、`soak.json`、`soak.json.progress.jsonl`、`verified.json` 以及 1h 的四份 `recovery-*.json`。记录测试人、主机与可用资源、起止时间、异常和复核结论。**不要对外发送 private 目录**，其中有临时库、浏览器结果、服务日志和可能包含会话信息的文件。

## 6　停止和排障

若演练报错且有进度，启动器会尝试保存 `incomplete.json`。突然断电、关闭终端或强制退出可能来不及写报告。恢复后在项目根目录运行以下命令，默认读取最近一次目录，可将 `$run` 指定为需要分析的目录。兼容旧版进度文件，无需启动服务。

```powershell
# 请替换为本机仓库路径
Set-Location -LiteralPath 'C:\code\mini-scada'
$base = Join-Path $env:LOCALAPPDATA 'MiniSCADA-Rehearsals'
$run = (Get-ChildItem -LiteralPath $base -Directory | Sort-Object Name -Descending | Select-Object -First 1).FullName
$meta = Get-Content "$run\environment.json" -Raw | ConvertFrom-Json
python.exe -B scripts/verify_runtime_endurance.py $meta.mode "$run\soak.json" --partial
```

`validWindows` 表示从第一窗起连续通过的窗口数，`firstInvalid` 显示首个异常窗口。末行断写、覆盖不足、离线、运行编号不符均停止累计。`hourlyHeapMedianMiB` 仅覆盖完整小时。此命令只做分段分析，始终返回 INCOMPLETE，不能用于完整验收。正式复核请用第 5 节命令。

- 中途停止用启动窗口的 Ctrl+C。若状态仍保留 RUNNING，按中断处理。确认本轮程序退出后在新目录从头开始。不要结束全部 Node、浏览器或同名服务进程。
- 缺少依赖时，在项目根目录的 PowerShell 中执行下列一次性准备。已有本机依赖时跳过。该操作需要可访问依赖源，且会重新安装 web 依赖，勿在测试进行中执行。
- 遇到 server.lock 写入拒绝时，选择当前用户可写、未被占用的本地输出目录。勿删除运行中服务的锁，勿指向现场数据目录。
- 8 小时已通过、24 小时中断时，保留前一轮，只重跑 24h。重跑时核对程序、浏览器和测试文件哈希是否一致，版本发生变化应重新建立同版证据。

```powershell
# 请替换为本机仓库路径
Set-Location -LiteralPath 'C:\code\mini-scada\web'
$env:Path = "$env:NVM_HOME\v24.19.0;$env:Path"
node.exe --version
python.exe --version
npm.cmd ci
if ($LASTEXITCODE -eq 0) { npx.cmd playwright install chromium }
# 请替换为本机仓库路径
Set-Location ..
```
