"""Update the standard Windows loopback installation from origin/main."""
import ctypes
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess as sp
import sys
import time
import urllib.request
from contextlib import closing

ROOT = Path(__file__).resolve().parents[1]
TMP = ROOT / ".tmp"
WEB = ROOT / "web"
DATA = ROOT / "data"
URL = "http://127.0.0.1:8080"
HTTP = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def output(*args):
    return sp.check_output(args, encoding="utf-8").strip()


def listener():
    # Query all listeners so a query failure cannot look like an unused port.
    raw = output("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", """
        $ErrorActionPreference='Stop'
        [Console]::OutputEncoding=[Text.Encoding]::UTF8
        $ids=@(Get-NetTCPConnection -State Listen | Where-Object LocalPort -eq 8080 |
            Select-Object -ExpandProperty OwningProcess -Unique)
        if (!$ids.Count) { 'null'; exit }
        if ($ids.Count -ne 1) { throw 'Multiple listeners on 8080' }
        Get-Process -Id $ids[0] | Select-Object Id,Path | ConvertTo-Json -Compress
    """)
    info = json.loads(raw)
    if not info:
        return None
    path = Path(info["Path"]).resolve()
    if path.parent != TMP or not re.fullmatch(r"mini-scada-[\w.-]+\.exe", path.name):
        raise RuntimeError(f"8080 被其他程序占用，已保留该进程 {path}")
    return info["Id"], path


def interrupt(pid):
    # Run in a separate helper to preserve the updater's own console.
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.FreeConsole()
    if not kernel.AttachConsole(pid):
        raise ctypes.WinError(ctypes.get_last_error())
    members = (ctypes.c_uint * 8)()
    count = kernel.GetConsoleProcessList(members, len(members))
    if count != 2 or set(members[:count]) != {os.getpid(), pid}:
        raise RuntimeError("服务与其他进程共享控制台，已取消停止操作")
    if not kernel.SetConsoleCtrlHandler(None, True) or not kernel.GenerateConsoleCtrlEvent(0, 0):
        raise ctypes.WinError(ctypes.get_last_error())
    time.sleep(0.3)


def stop(target):
    if listener() != target:
        raise RuntimeError("端口进程已变化，已取消切换")
    pid, _ = target
    sp.run([sys.executable, __file__, "--interrupt", str(pid)], check=True)
    sp.run(["powershell.exe", "-NoProfile", "-Command",
            f"$p=Get-Process -Id {pid} -ErrorAction SilentlyContinue; "
            "if ($p -and !$p.WaitForExit(30000)) {exit 1}; exit 0"], check=True)


def check_sources():
    changes = output("git", "status", "--porcelain", "--untracked-files=all").splitlines()
    if set(changes) - {"?? scripts/update_and_run.py", "?? update-and-run.cmd"}:
        raise RuntimeError("工作区有未提交改动，已保留本地文件并停止部署")


def build():
    if output("git", "branch", "--show-current") != "main":
        raise RuntimeError("请先切换到 main 分支")
    check_sources()
    sp.run(["git", "pull", "--ff-only", "origin", "main"], check=True)
    rev = output("git", "rev-parse", "HEAD")
    if rev != output("git", "rev-parse", "origin/main"):
        raise RuntimeError("本地含未推送的提交，已保留本地代码并停止部署")
    print(f"正在构建 {rev[:7]}")
    if os.getenv("NVM_HOME"):
        versions = Path(os.environ["NVM_HOME"]).glob("v24.*")
        available = [v for v in versions if (v / "node.exe").exists()]
        if available:
            node_dir = max(available, key=lambda v: tuple(map(int, v.name[1:].split("."))))
            os.environ["PATH"] = str(node_dir) + os.pathsep + os.environ["PATH"]
    npm = shutil.which("npm.cmd")
    if not npm:
        raise RuntimeError("未找到 npm.cmd")
    fingerprint = hashlib.sha256(output("node", "-v").encode())
    for filename in ("package.json", "package-lock.json"):
        fingerprint.update((WEB / filename).read_bytes())
    marker = WEB / "node_modules/.mini-scada-installed"
    if not marker.exists() or marker.read_text() != fingerprint.hexdigest():
        sp.run([npm, "ci", "--no-audit", "--no-fund"], cwd=WEB, check=True)
        marker.write_text(fingerprint.hexdigest())
    sp.run([npm, "run", "build:prod"], cwd=WEB, check=True)
    html = (WEB / "dist/index.html").read_text(encoding="utf-8")
    asset = re.search(r'src="(/assets/[^"]+\.js)"', html)
    if not asset or not (WEB / "dist" / asset[1][1:]).is_file():
        raise RuntimeError("未找到前端入口文件")
    exe = TMP / f"mini-scada-{rev[:7]}-{time.time_ns()}.exe"
    sp.run(["go", "build", "-trimpath", "-o", exe, "./cmd/server"], check=True)
    meta = output("go", "version", "-m", exe)
    check_sources()
    if f"vcs.revision={rev}" not in meta or output("git", "rev-parse", "HEAD") != rev:
        raise RuntimeError("构建版本与远程提交不一致")
    return exe, asset[1]


def backup(folder):
    folder.mkdir()
    with closing(sqlite3.connect((DATA / "config.db").as_uri() + "?mode=ro", uri=True)) as src:
        with closing(sqlite3.connect(folder / "config.db")) as dst:
            src.backup(dst)
            if dst.execute("PRAGMA integrity_check").fetchall() != [("ok",)]:
                raise RuntimeError("配置备份完整性检查失败")
    if (DATA / "import-originals").exists():
        shutil.copytree(DATA / "import-originals", folder / "import-originals")
    print("已备份配置和导入原件", folder)


def start(exe):
    startup = sp.STARTUPINFO()
    startup.dwFlags |= sp.STARTF_USESHOWWINDOW
    startup.wShowWindow = sp.SW_HIDE
    with exe.with_suffix(".log").open("ab") as log:
        return sp.Popen([exe], cwd=ROOT, startupinfo=startup, stdin=sp.DEVNULL,
                        stdout=log, stderr=sp.STDOUT, creationflags=sp.CREATE_NEW_CONSOLE)


def verify(process, exe, asset=None):
    deadline = time.monotonic() + 45
    while process.poll() is None and time.monotonic() < deadline:
        try:
            with HTTP.open(URL + "/api/v1/health/ready", timeout=3) as response:
                if response.status == 200:
                    break
        except OSError:
            pass
        time.sleep(0.5)
    else:
        raise RuntimeError(f"服务启动失败或超时，日志位于 {exe.with_suffix('.log')}")
    if listener() != (process.pid, exe):
        raise RuntimeError("8080 监听进程与启动的程序不符")
    with HTTP.open(URL, timeout=5) as response:
        html = response.read().decode()
    if asset:
        if asset not in html:
            raise RuntimeError("首页与新版资源不匹配")
        with HTTP.open(URL + asset, timeout=5) as response:
            if response.status != 200 or not response.read(1):
                raise RuntimeError("新版资源加载失败")
    print(f"服务已就绪 {URL}  PID {process.pid}  {exe.name}")


def update():
    if os.getenv("MINISCADA_DATA") or os.getenv("MINISCADA_LISTEN"):
        raise RuntimeError("本脚本仅用于默认 data 目录和本机 8080 端口")
    old = listener()
    exe, asset = build()
    backup(TMP / ("backup-" + exe.stem))
    new = None
    try:
        if old:
            print("正在停止旧版本", old[1].name)
            stop(old)
        elif listener():
            raise RuntimeError("构建期间端口已被占用")
        new = start(exe)
        verify(new, exe, asset)
    except Exception:
        if old:
            print("升级验证失败，尝试恢复旧程序，保留当前数据库")
            if new and new.poll() is None:
                stop((new.pid, exe))
            if listener() is None:
                verify(start(old[1]), old[1])
        raise


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "--interrupt":
        interrupt(int(sys.argv[2]))
    else:
        import msvcrt
        os.chdir(ROOT)
        TMP.mkdir(exist_ok=True)
        try:
            with (TMP / "update.lock").open("a+b") as lock:
                lock.seek(0)
                try:
                    msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
                except OSError as exc:
                    raise RuntimeError("无法锁定更新文件，请检查是否已有更新正在运行") from exc
                update()
        except Exception as error:
            print("更新未完成", error, file=sys.stderr)
            sys.exit(1)
