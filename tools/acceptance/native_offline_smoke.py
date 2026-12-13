#!/usr/bin/env python3
"""Native Linux smoke for a prebuilt Mini SCADA binary. No external services."""
import argparse
import datetime
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import platform
import secrets
import socket
import struct
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

ARCH = {"x86_64": ("amd64", 62), "aarch64": ("arm64", 183)}
MAX_FIXTURE = 16 * 1024 * 1024


def ensure(condition, message):
    if not condition:
        raise RuntimeError(message)


def sha256_file(path):
    digest = hashlib.sha256()
    with path.open("rb") as fd:
        for chunk in iter(lambda: fd.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def attest_native(path, required):
    ensure(platform.system() == "Linux" and platform.machine() in ARCH, "需要 Linux amd64 或 arm64 主机")
    arch, machine = ARCH[platform.machine()]
    ensure(arch == required, f"宿主为 {arch}，与要求的 {required} 不一致")
    with path.open("rb") as fd:
        header = fd.read(20)
    ensure(len(header) == 20 and header[:5] == b"\x7fELF\x02" and header[5] == 1 and
           int.from_bytes(header[18:20], "little") == machine, "二进制不是要求架构的 64 位 ELF")
    return arch


def loopback_only(links, route_tables):
    """Fail closed. Merely clearing proxy variables is not proof of isolation."""
    ensure(any(x.get("ifname") == "lo" and "UP" in x.get("flags", []) for x in links), "回环网卡未启用")
    ensure(not any(x.get("ifname") != "lo" and "UP" in x.get("flags", []) for x in links), "存在启用的非回环网卡")
    for routes in route_tables:
        for route in routes:
            ensure(route.get("dev") == "lo" or
                   route.get("type") in {"unreachable", "prohibit", "blackhole", "throw"},
                   "存在非回环或无法判定的路由")


def ip_json(*args):
    try:
        raw = subprocess.check_output(["ip", "-j", *args], timeout=3, stderr=subprocess.DEVNULL)
        return json.loads(raw)
    except (OSError, subprocess.SubprocessError, ValueError) as error:
        raise RuntimeError("无法证明外网隔离；需要 iproute2 并读取链路与路由") from error


def attest_proc_tables(device_table, ipv4_table, ipv6_table, flags):
    """A stricter alternative to iproute2: no other link, even if down."""
    devices = device_table.splitlines()
    ensure(len(devices) >= 3 and "|" in devices[0] and "|" in devices[1], "无法识别回环设备表")
    interfaces = []
    for row in devices[2:]:
        columns = row.split(":", 1)
        ensure(len(columns) == 2 and len(columns[1].split()) == 16, "无法识别设备表记录")
        interfaces.append(columns[0].strip())
    ensure(interfaces == ["lo"], "内核命名空间必须只有一个回环接口")
    ipv4 = ipv4_table.splitlines()
    ensure(ipv4 and ipv4[0].split()[:4] == ["Iface", "Destination", "Gateway", "Flags"], "无法读取 IPv4 路由表")
    for row in ipv4[1:]:
        columns = row.split()
        ensure(len(columns) == 11 and columns[0] == "lo", "存在非回环或无法判定的 IPv4 路由")
    for row in ipv6_table.splitlines():
        columns = row.split()
        ensure(len(columns) == 10 and columns[-1] == "lo", "存在非回环或无法判定的 IPv6 路由")
    # Linux IFF_UP (0x1) and IFF_LOOPBACK (0x8).
    ensure((flags & 0x9) == 0x9, "回环网卡未启用")


def attest_proc_loopback():
    import fcntl  # Linux-only path; the parsers remain testable elsewhere.
    root = Path("/proc/self/net")
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        # Linux SIOCGIFFLAGS, struct ifreq for the two supported 64-bit ABIs.
        ifreq = struct.pack("16sh22x", b"lo", 0)
        flags = struct.unpack("16sh22x", fcntl.ioctl(sock, 0x8913, ifreq))[1]
    network_tables = [(root / name).read_text(encoding="ascii")
                      for name in ("dev", "route", "ipv6_route")]
    attest_proc_tables(*network_tables, flags)


def attest_network(use_proc):
    if use_proc:
        attest_proc_loopback()
    else:
        loopback_only(ip_json("link", "show"),
                      [ip_json(f"-{fam}", "route", "show", "table", "all") for fam in (4, 6)])


class RejectRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, hdrs, newurl):
        raise RuntimeError(f"验收接口不允许跳转: HTTP {code}")


class Client:
    def __init__(self, base):
        self.base = base
        self.csrf = ""
        self.http = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), RejectRedirect(),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())
        )

    def get(self, path, method="GET", body=None, content_type=None, statuses=(200,), raw=False):
        ensure(path.startswith("/") and not path.startswith("//"), "只能请求当前回环服务")
        headers = {"Origin": self.base}
        if self.csrf and method != "GET":
            headers["X-CSRF-Token"] = self.csrf
        if body is not None:
            if content_type is None:
                body = json.dumps(body, ensure_ascii=False).encode()
                content_type = "application/json"
            headers["Content-Type"] = content_type
        req = urllib.request.Request(self.base + path, data=body, headers=headers, method=method)
        try:
            res = self.http.open(req, timeout=8)
        except urllib.error.HTTPError as error:
            res = error
        with res:
            status = res.status
            ensure(status in statuses, f"{method} {path.split('?')[0]} 意外返回 HTTP {status}")
            if raw:
                return status, res.headers
            content = res.read(16 * 1024 * 1024 + 1)
            ensure(len(content) <= 16 * 1024 * 1024, "验收响应超出 16 MiB")
            if status >= 400:
                return status
            return json.loads(content).get("data")


def wait_for(predicate, limit=20):
    end = time.monotonic() + limit
    while time.monotonic() < end:
        result = predicate()
        if result:
            return result
        time.sleep(0.2)
    raise RuntimeError("等待验收状态超时")


def multipart(fixture, version):
    boundary = "scada-" + secrets.token_hex(8)
    segments = [f"--{boundary}\r\nContent-Disposition: form-data; name=\"{name}\"\r\n\r\n{value}\r\n".encode()
                for name, value in (("mode", "editable"), ("expectedVersion", version))]
    segments.append(f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"smoke-fixture.mgp\"\r\n"
                    "Content-Type: application/octet-stream\r\n\r\n".encode() + fixture + b"\r\n")
    segments.append(f"--{boundary}--\r\n".encode())
    return b"".join(segments), f"multipart/form-data; boundary={boundary}"


def perform(args, binary, results):
    fixture = args.fixture.resolve()
    ensure(fixture.is_file() and 0 < fixture.stat().st_size <= MAX_FIXTURE, "需要 16 MiB 以内的本地 MGP 样例")
    data = fixture.read_bytes()
    ensure(0 < len(data) <= MAX_FIXTURE, "样例大小变化")
    results["fixtureSha256"] = hashlib.sha256(data).hexdigest()
    with tempfile.TemporaryDirectory(prefix="mini-scada-native-smoke-") as td:
        tmp = Path(td)
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        base = f"http://127.0.0.1:{port}"
        env = {k: v for k, v in os.environ.items() if not k.startswith("MINISCADA_") and not k.lower().endswith("_proxy")}
        env.update(MINISCADA_LISTEN=f"127.0.0.1:{port}", MINISCADA_DATA=str(tmp / "data"))
        with (tmp / "server.log").open("wb") as log:
            proc = subprocess.Popen([str(binary)], cwd=td, env=env, stdin=subprocess.DEVNULL, stdout=log, stderr=log)
            try:
                admin = Client(base)
                def ready():
                    ensure(proc.poll() is None, "服务在就绪前退出")
                    try:
                        return admin.get("/api/v1/health/live").get("status") == "live"
                    except (RuntimeError, urllib.error.URLError, AttributeError):
                        return False
                wait_for(ready)
                results["steps"].append("http-health")
                admin.get("/",raw=True)
                _, headers = admin.get("/fonts/noto-sans-sc.ttf", "HEAD", raw=True)
                ensure(headers.get("Content-Type","").startswith("font/") and int(headers.get("Content-Length","0"))>1000,
                       "嵌入中文字体不可用")
                results["steps"].append("embedded-web-and-font")
                credentials = {"username":"admin","password":secrets.token_hex(18)}
                api = "/api/v1"
                admin.get(api+"/auth/setup","POST",credentials)
                admin.csrf = admin.get(api+"/auth/login","POST",credentials)["csrfToken"]
                slug = "native-smoke"
                screen = admin.get(api+"/screens","POST",{"name":"原生验收","slug":slug,"mode":"editable"})
                path = api+"/screens/"+screen["id"]
                raw, kind = multipart(data,screen["version"])
                task = admin.get(path+"/import","POST",raw,kind,statuses=(202,))
                def imported():
                    item = admin.get(api+"/import-tasks/"+task["id"])
                    ensure(item["status"] not in {"failed","cancelled"}, f"MGP 导入失败: {item['status']}")
                    return item if item["status"]=="completed" else None
                task_info=wait_for(imported,40)
                doc=admin.get(path+"/draft")
                ensure(doc["scene"]["schemaVersion"]==1 and doc["versionId"]==task_info["draftVersionId"],"导入草稿版本不一致")
                results["steps"].append("native-mgp-import")
                conn=admin.get(api+"/connections","POST",{"name":"隔离仿真","protocol":"simulator"})
                point=admin.get(api+"/points","POST",{"connectionId":conn["id"],"code":"SMOKE-PV","name":"隔离仿真值",
                    "type":"float64","scanMs":100,"historyMode":"off","source":{"kind":"constant","value":12}})
                admin.get(api+"/connections/"+conn["id"]+"/start","POST")
                scene=doc["scene"]
                layer=scene["layers"][0]["id"]
                marker="offline-native-smoke"
                scene["objects"].append({"id":marker,"type":"text","layerId":layer,"transform":[1,0,0,1,20,20],
                    "geometry":{"text":"离线验收","width":100,"height":35},"style":{"fill":"#124080"},
                    "bindings":[{"property":"text","op":"identity","pointIds":[point["id"]]}],"actions":[]})
                ver=admin.get(path)["version"]
                admin.get(path+"/draft","PUT",{"expectedVersion":ver,"scene":scene})
                saved=admin.get(path+"/draft")
                ensure(saved["versionId"]!=doc["versionId"] and any(o["id"]==marker for o in saved["scene"]["objects"]),"草稿回读不一致")
                admin.get(path+"/publish","POST",{"expectedVersion":admin.get(path)["version"],"confirmWarnings":True})
                ensure(admin.get(path)["publishedVersionId"]==saved["versionId"],"发布版本不一致")
                results["steps"].append("edit-save-publish")
                token=admin.get(path+"/tokens","POST",{"expiresInHours":1})["token"]
                view=Client(base)
                view_root=api+"/runtime/"+slug
                ensure(view.get(view_root+"/scene",statuses=(401,))==401,"未持令牌不能读发布图")
                view.get(view_root+"/exchange","POST",{"token":token})
                published=view.get(view_root+"/scene")
                ensure(any(o["id"]==marker for o in published["objects"]),"令牌访问的不是已发布画面")
                ensure(view.get(api+"/screens",statuses=(401,))==401,"运行会话不应具有管理员权限")
                def good():
                    answer=view.get(view_root+"/values?version="+saved["versionId"])
                    ensure(answer["versionId"]==saved["versionId"],"运行数据版本错误")
                    return next((x for x in answer["items"] if x.get("pointId")==point["id"] and x.get("quality")=="good"
                                 and x.get("value")==12 and x.get("receivedTime")),None)
                wait_for(good)
                view.get("/view/"+slug,raw=True)
                results["steps"].append("scoped-view-and-good-simulator-sample")
            finally:
                proc.terminate()
                try:
                    proc.wait(timeout=8)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=4)


def main():
    cli=argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--binary",type=Path,required=True)
    cli.add_argument("--fixture",type=Path,required=True)
    cli.add_argument("--architecture",choices=("amd64","arm64"),required=True)
    cli.add_argument("--expected-sha256")
    network = cli.add_mutually_exclusive_group()
    network.add_argument("--development-loopback", action="store_true", help="只验本机运行，不计入严格离线验收")
    network.add_argument("--strict-proc-loopback", action="store_true",
                         help="无 netlink 时由 /proc 和 ioctl 严格确认命名空间只有回环接口")
    args=cli.parse_args()
    binary=args.binary.resolve()
    results={"utc":datetime.datetime.now(datetime.timezone.utc).isoformat(),"steps":[],"networkAttested":False}
    try:
        results["nativeArchitecture"]=attest_native(binary,args.architecture)
        digest=results["binarySha256"]=sha256_file(binary)
        if args.expected_sha256:
            ensure(digest==args.expected_sha256.lower(),"二进制与预期 SHA-256 不符")
        if not args.development_loopback:
            ensure(args.expected_sha256,"严格离线验收需要独立提供的预期 SHA-256")
            attest_network(args.strict_proc_loopback)
        perform(args,binary,results)
        if not args.development_loopback:
            attest_network(args.strict_proc_loopback)
            results["networkAttested"]=True
            results["networkProof"]="linux-proc-loopback-only" if args.strict_proc_loopback else "iproute2"
        results["result"]="passed"
    except (KeyError, OSError, ValueError, RuntimeError) as error:
        results["result"]="failed"
        results["error"]=str(error)
    print(json.dumps(results,ensure_ascii=False,indent=2))
    return 0 if results["result"]=="passed" else 1


if __name__=="__main__":
    raise SystemExit(main())
