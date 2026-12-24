# -*- coding: utf-8 -*-
"""
probe_aiqicha - 爱企查接口探测(诊断工具)
用 Playwright 真实浏览器访问 爱企查, 监听所有 XHR/fetch 的 JSON 响应,
推断搜索/企业详情/对外投资/股东信息 的实际接口。日常接口变动时重跑诊断。

用法:
    py probe_aiqicha.py                              # 默认探测 北京京东世纪贸易有限公司
    py probe_aiqicha.py "腾讯科技有限公司"             # 指定公司
    py probe_aiqicha.py --headed                     # 显示浏览器窗口(调试)

config.json 的 cookie 非空时自动注入登录态(强烈建议, 未登录列表接口大概率受限)。
结果: 终端打印端点清单 + probe_out/capture.json(完整样本) + 截图。
"""
import argparse
import json
import re
import sys
import time
from pathlib import Path
from urllib.parse import quote

from playwright.sync_api import sync_playwright

ROOT = Path(__file__).parent
OUT = ROOT / "probe_out"

STEALTH_JS = """
Object.defineProperty(navigator, 'webdriver', {get: () => undefined});
window.chrome = window.chrome || {runtime: {}};
Object.defineProperty(navigator, 'languages', {get: () => ['zh-CN','zh','en']});
Object.defineProperty(navigator, 'plugins', {get: () => [1,2,3,4,5]});
"""

UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
      "(KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36")


def load_cookie():
    cfg_path = ROOT / "config.json"
    if not cfg_path.exists():
        return ""
    try:
        cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
        return (cfg.get("cookie") or "").strip()
    except Exception:
        return ""


def cookie_items(raw):
    """'k1=v1; k2=v2' -> playwright add_cookies 列表(域 .baidu.com)"""
    items = []
    for part in raw.split(";"):
        if "=" in part:
            k, v = part.strip().split("=", 1)
            if k and v:
                items.append({"name": k, "value": v,
                              "domain": ".baidu.com", "path": "/"})
    return items


class Capture:
    def __init__(self):
        self.records = []
        self._seen = set()

    def on_response(self, resp):
        try:
            req = resp.request
            if req.resource_type not in ("xhr", "fetch"):
                return
            ctype = resp.headers.get("content-type", "")
            body = ""
            if "json" in ctype:
                body = resp.text()
            interesting = {}
            for k, v in req.headers.items():
                if k.lower() in ("cookie", "ymg_ssr", "zx-open-url", "x-requested-with",
                                 "referer", "token", "aix-request-id"):
                    interesting[k] = v[:400]
            self.records.append({
                "url": resp.url,
                "method": req.method,
                "post_data": req.post_data,
                "req_headers": interesting,
                "status": resp.status,
                "content_type": ctype,
                "body": body[:4000],
            })
        except Exception as e:
            self.records.append({"url": "<error>", "error": str(e)})


def bing_resolve(page, company):
    """爱企查搜索被拦时的兜底: 用 Bing 搜 site:aiqicha.baidu.com 拿详情页链接"""
    try:
        page.goto("https://www.bing.com/search?q=" +
                  quote(f"site:aiqicha.baidu.com {company}"),
                  wait_until="domcontentloaded", timeout=45000)
        page.wait_for_timeout(4000)
        href = page.evaluate("""() => {
            for (const a of document.querySelectorAll('a[href*="company_detail_"]'))
                return a.href;
            return null;
        }""")
        if href:
            print(f"    Bing 解析到: {href}")
        return href
    except Exception as e:
        print(f"    Bing 解析失败: {e}")
        return None


def dump(capture, tag):
    print(f"\n===== XHR 捕获({tag}) =====")
    shown = 0
    for r in capture.records:
        url = r.get("url", "")
        base = re.sub(r"([?&])(p|page|pn)=\d+", r"\1<N>", url)
        if base in capture._seen:
            continue
        capture._seen.add(base)
        shown += 1
        mark = "*" if "json" in r.get("content_type", "") else " "
        print(f" {mark} [{r.get('status')}] {r.get('method')} {url[:150]}")
        if r.get("post_data"):
            print(f"        POST: {r['post_data'][:200]}")
    if not shown:
        print(" (无新增)")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("company", nargs="?", default="北京京东世纪贸易有限公司")
    ap.add_argument("--headed", action="store_true")
    ap.add_argument("--edge", action="store_true", help="用本机 Edge 真实通道(默认 bundled chromium)")
    ap.add_argument("--url", help="直接打开指定详情页URL(跳过搜索), 如 https://aiqicha.baidu.com/company_detail_123")
    args = ap.parse_args()

    OUT.mkdir(exist_ok=True)
    cookie = load_cookie()
    print(f"[probe] 公司: {args.company} | Cookie: {'已注入' if cookie else '未配置(匿名)'}")

    cap = Capture()
    with sync_playwright() as pw:
        kw = {"headless": not args.headed}
        if args.edge:
            kw = {"channel": "msedge", "headless": not args.headed}
        browser = pw.chromium.launch(**kw)
        ctx = browser.new_context(user_agent=UA, viewport={"width": 1440, "height": 900},
                                  locale="zh-CN")
        if cookie:
            ctx.add_cookies(cookie_items(cookie))
        page = ctx.new_page()
        page.add_init_script(STEALTH_JS)
        page.on("response", cap.on_response)

        # ---- 0) 首页预热(建立 BAIDUID 等基础会话) ----
        if not args.url:
            print("\n[0] 首页预热 ...")
            try:
                page.goto("https://aiqicha.baidu.com/", wait_until="domcontentloaded",
                          timeout=45000)
                page.wait_for_timeout(5000)
            except Exception as e:
                print(f"    首页异常(继续): {e}")

        # ---- 1) 搜索页(或 Bing 兜底)拿详情页链接 ----
        detail_href = None
        if args.url:
            detail_href = args.url if args.url.startswith("http") \
                else f"https://aiqicha.baidu.com{args.url}"
        else:
            print("\n[1] 打开搜索页 ...")
            page.goto(f"https://aiqicha.baidu.com/s?q={args.company}",
                      wait_until="domcontentloaded", timeout=45000)
            page.wait_for_timeout(6000)
            page.screenshot(path=str(OUT / "01_search.png"), full_page=False)
            dump(cap, "搜索页")
            link = page.locator('a[href*="/company_detail_"]').first
            if link.count():
                detail_href = link.get_attribute("href")
            else:
                print("    搜索被拦(验证码/登录墙), 尝试 Bing 解析 pid ...")
                detail_href = bing_resolve(page, args.company)
        if not detail_href:
            print("[abort] 未能解析详情页链接。请配置 config.json 的 cookie 后重试。")
            browser.close()
            return

        # ---- 2) 进公司详情 ----
        print(f"\n[2] 打开公司详情页 ...")
        m = re.search(r"company_detail_(\d+)", detail_href)
        pid = m.group(1) if m else "?"
        print(f"    pid={pid} href={detail_href}")
        detail_url = detail_href if detail_href.startswith("http") \
            else f"https://aiqicha.baidu.com{detail_href}"
        page.goto(detail_url, wait_until="domcontentloaded", timeout=45000)
        page.wait_for_timeout(6000)
        page.screenshot(path=str(OUT / "02_detail.png"), full_page=False)
        # 详情页 HTML 内嵌 pageData(基本工商信息/实控人等), 单独提取
        try:
            page_data = page.evaluate("() => window.pageData || null")
            if page_data:
                (OUT / "pageData.json").write_text(
                    json.dumps(page_data, ensure_ascii=False, indent=1), encoding="utf-8")
                print(f"    window.pageData 已保存({len(json.dumps(page_data))} 字节)")
        except Exception as e:
            print(f"    pageData 提取失败: {e}")
        dump(cap, "详情页初始")

        # ---- 3) 逐个点标签: 对外投资 / 股东信息 ----
        for tab_text in ["对外投资", "股东信息", "股权穿透图"]:
            try:
                print(f"\n[3] 点击标签: {tab_text} ...")
                tab = page.locator(f"text={tab_text}").first
                tab.scroll_into_view_if_needed()
                tab.click(timeout=8000)
                page.wait_for_timeout(5000)
                page.screenshot(path=str(OUT / f"03_tab_{tab_text}.png"),
                                full_page=False)
                dump(cap, tab_text)
                # 翻一页, 捕捉分页参数
                nxt = page.locator("text=下一页").first
                if nxt.count() and nxt.is_visible():
                    nxt.click(timeout=4000)
                    page.wait_for_timeout(4000)
                    dump(cap, tab_text + "-第2页")
            except Exception as e:
                print(f"    点击 {tab_text} 失败: {e}")

        # ---- 4) 汇总保存 ----
        (OUT / "capture.json").write_text(
            json.dumps(cap.records, ensure_ascii=False, indent=1), encoding="utf-8")
        print(f"\n[done] 完整捕获见 {OUT / 'capture.json'}, 截图见 probe_out/*.png")
        browser.close()


if __name__ == "__main__":
    main()
