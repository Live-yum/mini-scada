# -*- coding: utf-8 -*-
"""mini-scada ↔ TopStack UI 比对采集脚本（收编自 UI 对齐期间验证过的采集逻辑）。

用法（在仓库根或任意目录执行，需 Python + playwright）：
  python compare_capture.py pages      # 采集 mini 侧 9 个关键页（1440x900）
  python compare_capture.py panels     # 采集两端编辑器图标/图库/组件面板
  python compare_capture.py hover      # 采集两端图标条目 hover/选中态
  python compare_capture.py all        # 以上全部

输出目录：--out（默认 ./cmp-out），可直接与 docs/ui-align-review/topstack/ 的参考图并排比对。

已验证的关键细节（勿删）：
- mini 登录：原生 setter 写值后必须延迟 ~600ms 再点登录按钮，否则 Vue 状态未同步点击无效；
- mini 路由为 hash 模式（/#/overview），直拼 /overview 会 404；
- mini 编辑器入口：画面列表「打开编辑器」按钮 → 弹窗内「选择图纸」下拉 →「打开」；
- TopStack 编录器 UI 为 canvas 渲染（无 DOM 可点），面板标签用坐标点击（y=103：图纸15 图标55 图库95 组件135 资源170）；
- TopStack 登录后可能弹「初始密码」提示，需点「跳过」；编辑器可能开为新标签页。
"""
import argparse
import os

from playwright.sync_api import sync_playwright

MINI = "http://127.0.0.1:8080"
TOPSTACK = "http://localhost:8000"
USER, PASS = "admin", "aA1159878556"

MINI_PAGES = [
    ("01_overview", "/overview"),
    ("02_connections", "/connections"),
    ("03_devices", "/devices"),
    ("04_points", "/points"),
    ("05_realtime", "/realtime"),
    ("06_alarms", "/alarms"),
    ("07_history", "/history"),
    ("08_screens", "/screens"),
    ("09_settings", "/settings/general"),
]

# TopStack 编辑器左面板标签的 canvas 坐标（视口 1440x900）
TOPSTACK_TAB_X = {"图标": 55, "图库": 95, "组件": 135, "资源": 170}


def mini_login(pg):
    pg.goto(MINI + "/#/overview", wait_until="networkidle")
    pg.wait_for_timeout(1200)
    pg.evaluate("""() => {
      const ins = document.querySelectorAll('input');
      const set = (el, v) => { const proto = Object.getPrototypeOf(el); Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
      if (ins.length >= 2) { set(ins[0], %r); set(ins[1], %r); }
    }""" % (USER, PASS))
    pg.wait_for_timeout(600)  # 关键：等 Vue 状态同步
    pg.evaluate("() => { const btn=[...document.querySelectorAll('button')].find(b=>b.textContent.includes('登录')); btn && btn.click(); }")
    pg.wait_for_timeout(2500)


def mini_open_editor(pg):
    pg.goto(MINI + "/#/screens", wait_until="networkidle")
    pg.wait_for_timeout(1000)
    pg.locator("button.open-editor").click()
    pg.wait_for_timeout(800)
    dlg = pg.locator("dialog:has(#open-editor-title)")
    dlg.locator("label:has-text('选择图纸') select").select_option(index=0)
    dlg.locator("button:has-text('打开')").click()
    pg.wait_for_timeout(4000)


def topstack_login(ctx):
    pg = ctx.new_page()
    pg.goto(TOPSTACK + "/console/overview", wait_until="domcontentloaded", timeout=45000)
    pg.wait_for_timeout(2500)
    if pg.query_selector('input[type="password"]'):
        for sel in ('input[name="username"]', 'input:not([type="password"]):not([type="hidden"])'):
            el = pg.query_selector(sel)
            if el and el.is_visible():
                el.fill(USER)
                break
        pg.fill('input[type="password"]', PASS)
        pg.wait_for_timeout(400)
        (pg.query_selector(".el-button--primary") or pg.query_selector("button")).click()
        pg.wait_for_timeout(4500)
    # 关闭「初始密码」提示（点「跳过」，勿点「修改」）
    for _ in range(3):
        try:
            el = pg.locator('.el-dialog button:has-text("跳过")').first
            if el.is_visible(timeout=400):
                el.click(timeout=2000)
                pg.wait_for_timeout(700)
            else:
                break
        except Exception:
            break
    return pg


def topstack_open_editor(ctx, pg):
    pg.goto(TOPSTACK + "/topv/dev/graph", wait_until="domcontentloaded", timeout=45000)
    pg.wait_for_timeout(5000)
    for p in ctx.pages:  # 编辑器可能开为新标签
        if "graph" in p.url:
            pg = p
    pg.wait_for_timeout(1500)
    return pg


def shot(pg, path):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    pg.screenshot(path=path)
    print("saved", path)


def capture_pages(b, out):
    pg = b.new_page(viewport={"width": 1440, "height": 900})
    mini_login(pg)
    for name, route in MINI_PAGES:
        pg.goto(MINI + "/#" + route, wait_until="networkidle")
        pg.wait_for_timeout(800)
        shot(pg, os.path.join(out, "pages", name + ".png"))
    pg.close()


def capture_panels(b, out):
    pg = b.new_page(viewport={"width": 1440, "height": 900})
    mini_login(pg)
    mini_open_editor(pg)
    for tab in ("图标", "图库", "组件"):
        pg.locator("button, [role=tab]").filter(has_text=tab).first.click()
        pg.wait_for_timeout(1200)
        shot(pg, os.path.join(out, "panels", "mini_%s.png" % tab))
    pg.close()

    ctx = b.new_context(viewport={"width": 1440, "height": 900})
    pg = topstack_login(ctx)
    pg = topstack_open_editor(ctx, pg)
    shot(pg, os.path.join(out, "panels", "topstack_default.png"))
    for tab, x in TOPSTACK_TAB_X.items():
        pg.mouse.click(x, 103)  # canvas 标签坐标点击
        pg.wait_for_timeout(1500)
        shot(pg, os.path.join(out, "panels", "topstack_%s.png" % tab))
    ctx.close()


def capture_hover(b, out):
    pg = b.new_page(viewport={"width": 1440, "height": 900})
    mini_login(pg)
    mini_open_editor(pg)
    pg.locator("button, [role=tab]").filter(has_text="图标").first.click()
    pg.wait_for_timeout(1200)
    tile = pg.locator(".preset-list .preset-card").first
    tile.hover()
    pg.wait_for_timeout(500)
    shot(pg, os.path.join(out, "hover", "mini_hover.png"))
    tile.click()
    pg.wait_for_timeout(600)
    shot(pg, os.path.join(out, "hover", "mini_selected.png"))
    pg.close()

    ctx = b.new_context(viewport={"width": 1440, "height": 900})
    pg = topstack_login(ctx)
    pg = topstack_open_editor(ctx, pg)
    pg.mouse.click(TOPSTACK_TAB_X["图标"], 103)
    pg.wait_for_timeout(1500)
    pg.mouse.dblclick(37, 470)  # 6-13 文件夹缩略图
    pg.wait_for_timeout(2000)
    pg.mouse.move(35, 470)  # 图标条目
    pg.wait_for_timeout(800)
    shot(pg, os.path.join(out, "hover", "topstack_hover.png"))
    pg.mouse.click(35, 470)
    pg.wait_for_timeout(800)
    shot(pg, os.path.join(out, "hover", "topstack_selected.png"))
    ctx.close()


def main():
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("mode", choices=["pages", "panels", "hover", "all"], nargs="?", default="all")
    ap.add_argument("--out", default="cmp-out")
    args = ap.parse_args()
    with sync_playwright() as b0:
        b = b0.chromium.launch(headless=True)
        try:
            if args.mode in ("pages", "all"):
                capture_pages(b, args.out)
            if args.mode in ("panels", "all"):
                capture_panels(b, args.out)
            if args.mode in ("hover", "all"):
                capture_hover(b, args.out)
        finally:
            b.close()
    print("DONE")


if __name__ == "__main__":
    main()
