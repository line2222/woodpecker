# -*- coding: utf-8 -*-
"""
beian_recon - 基于工信部备案系统的 SRC 资产收集工具
输入单位名称，自动查询 beian.miit.gov.cn 上的 网站 / APP / 小程序 / 快应用 备案，
输出结构化记录(JSON/CSV)与按 eTLD+1 归并的根域名列表。

用法:
    py beian_recon.py "深圳市腾讯计算机系统有限公司"                 # 单单位
    py beian_recon.py --batch units.txt --tabs 网站,APP,小程序      # 批量(断点续跑)

关键机制(踩坑实录):
    1. 强制直连: 备案站拒绝代理/境外出口 IP(521), --no-proxy-server
    2. stealth 补丁: 加速乐 JS 检测 navigator.webdriver 等自动化特征
    3. 滑块验证码: Sobel 列投影定位缺口, 服务端只校验最终x, 无轨迹校验
    4. 限流(核心坑): queryByCondition 返回 HTTP200 + code=429 时页面静默显示
       空, 是批量假阴性的根源 -> 必须 429 感知 + 退避重试 + 低并发
    5. 会话轮换: 页面 token TTL 约5分钟, 每SESSION_UNITS家换新浏览器会话
"""
import argparse
import base64
import csv
import json
import random
import sys
import time
from datetime import datetime
from pathlib import Path

import cv2
import numpy as np
from playwright.sync_api import sync_playwright

BASE_URL = "https://beian.miit.gov.cn/"
API_PATTERN = "icpproject_query/api"
TABS = ["网站", "APP", "小程序", "快应用"]
SESSION_UNITS = 12   # 每个浏览器会话最多处理单位数

STEALTH_JS = """
Object.defineProperty(navigator, 'webdriver', {get: () => undefined});
window.chrome = window.chrome || {runtime: {}};
Object.defineProperty(navigator, 'languages', {get: () => ['zh-CN','zh','en']});
Object.defineProperty(navigator, 'plugins', {get: () => [1,2,3,4,5]});
"""


# ---------------------------------------------------------------- 验证码
def b64_to_cv(b64):
    img = np.frombuffer(base64.b64decode(b64), np.uint8)
    return cv2.imdecode(img, cv2.IMREAD_UNCHANGED)


def find_gap_x(bg_b64, piece_b64):
    """缺口左右两条竖直边缘在 Sobel 水平梯度列投影上形成峰值。"""
    bg = b64_to_cv(bg_b64)[:, :, :3]
    pw = b64_to_cv(piece_b64).shape[1]
    g = cv2.cvtColor(bg, cv2.COLOR_BGR2GRAY)
    sob = np.abs(cv2.Sobel(g, cv2.CV_32F, 1, 0))
    col = np.convolve(sob.sum(axis=0), np.ones(3) / 3, "same")
    best_x, best_s = 0, -1
    for x in range(80, len(col) - pw - 2):
        s = col[x] + col[x + pw]
        if s > best_s:
            best_s, best_x = s, x
    return best_x


def human_drag(page, handle, distance):
    box = handle.bounding_box()
    sx, sy = box["x"] + box["width"] / 2, box["y"] + box["height"] / 2
    page.mouse.move(sx, sy)
    page.mouse.down()
    for i in range(1, 33):
        t = i / 32
        page.mouse.move(sx + distance * t * t * (3 - 2 * t),
                        sy + (i % 4 - 1.5) * 0.8)
        time.sleep(0.03)
    page.mouse.move(sx + distance, sy)
    time.sleep(0.2)
    page.mouse.up()


def solve_captcha(page, max_retry=6):
    for attempt in range(max_retry):
        dlg = page.locator("#slidingPictures")
        if dlg.count() == 0 or not dlg.first.is_visible():
            return True
        try:
            bg = page.locator("#bgImg").get_attribute("src").split(",", 1)[1]
            piece = page.locator("#sildeImg").get_attribute("src").split(",", 1)[1]
            gap = find_gap_x(bg, piece)
            left = float(page.locator("#sildeImg").evaluate(
                "el => parseFloat(el.style.left)||0"))
            print(f"    [验证码] 尝试{attempt + 1}: 缺口x={gap}")
            human_drag(page, page.locator("#sildeBox"), gap - left)
            page.wait_for_timeout(3000)
        except Exception as e:
            print(f"    [验证码] 异常: {e}")
            page.wait_for_timeout(2000)
    dlg = page.locator("#slidingPictures")
    return not (dlg.count() and dlg.first.is_visible())


# ---------------------------------------------------------------- 代理池
class ProxyPool:
    """代理池: 支持静态列表 / 提取API动态模式。

    - 静态: --proxy 或 --proxy-file, 轮换取用, 失败淘汰, 空池回退直连
    - 动态: --proxy-url <提取API链接>, 每次 next() 调 API 拿一个新鲜短效 IP
      (适配"企业极速池"类 1 分钟短效产品; 配合 --session-units 1 使用)
    """

    def __init__(self, proxies=None, api_url=None):
        self.all = [p.strip() for p in (proxies or []) if p.strip()]
        self.api_url = api_url
        self.bad = set()
        self.idx = 0

    def _fetch_one(self):
        import urllib.request
        from urllib.parse import quote
        # 并发 worker 同时提取可能触发频率限制, 重试2次+随机退避
        for attempt in range(3):
            try:
                url = quote(self.api_url, safe=":/?&=%@#$+,;")
                req = urllib.request.Request(url, headers={"User-Agent": "Mozilla/5.0"})
                text = urllib.request.urlopen(req, timeout=15).read().decode(
                    "utf-8", errors="replace")
                for token in text.replace("\r", " ").replace("\n", " ").replace(
                        "|", " ").replace(",", " ").split():
                    if ":" in token and token[0].isdigit():
                        return f"http://{token}"
                print(f"[!] 提取API返回无有效IP: {text[:80]}")
            except Exception as e:
                print(f"[!] 提取API请求失败(重试{attempt + 1}): {e}")
            time.sleep(random.uniform(1, 2.5))
        return None

    def next(self):
        """取下一个可用代理; 拿不到返回 None(直连)。"""
        if self.api_url:
            return self._fetch_one()
        if not self.all:
            return None
        for _ in range(len(self.all)):
            p = self.all[self.idx % len(self.all)]
            self.idx += 1
            if p not in self.bad:
                return p
        print("[!] 代理池全部不可用, 回退直连(可能触发限流)")
        return None

    def mark_bad(self, proxy, reason=""):
        if not proxy:
            return
        if self.api_url:
            print(f"[!] 代理不可用已丢弃: {proxy} ({reason}), 下次提取新IP")
            return
        if proxy in self.all:
            self.bad.add(proxy)
            print(f"[!] 代理淘汰: {proxy} ({reason}) 剩余 {len(self.all) - len(self.bad)} 个")


# ---------------------------------------------------------------- 会话
def _make_ctx(browser, proxy):
    """在共享浏览器上开一个带独立代理的 context(每单位换IP, 免重复启动浏览器)。"""
    return browser.new_context(
        locale="zh-CN", viewport={"width": 1440, "height": 900},
        proxy={"server": proxy} if proxy else None)


def open_ready_page(p, headed, proxy=None, shared_browser=None):
    """开浏览器(或复用 shared_browser)+context, 返回 (browser, ctx, page, responses, signals)。"""
    if shared_browser is not None:
        browser = shared_browser
    else:
        browser = p.chromium.launch(
            headless=not headed,
            args=[("--disable-blink-features=AutomationControlled")] +
                 ([] if proxy else ["--no-proxy-server"]))
    ctx = _make_ctx(browser, proxy)
    ctx.add_init_script(STEALTH_JS)
    page = ctx.new_page()
    responses, signals = [], []

    def on_response(resp):
        if API_PATTERN not in resp.url:
            return
        if any(k in resp.url for k in ("/image/", "/auth", "portalHomePage",
                                       "latestMessage", "UpgradeNotice")):
            return
        try:
            data = resp.json()
        except Exception:
            return
        if "queryByCondition" in resp.url or "queryDetail" in resp.url:
            signals.append(data.get("code"))
            if "queryByCondition" in resp.url:  # 详情响应无total, 勿覆盖
                try:
                    page._last_total = int(
                        (data.get("params") or {}).get("total") or 0)
                except Exception:
                    pass
        body = data.get("params") if isinstance(data, dict) else None
        items = body.get("list") if isinstance(body, dict) else None
        if isinstance(items, list) and items:
            responses.extend(items)

    page.on("response", on_response)

    # 捕获最近一次查询请求的 token/sign/uuid(供详情接口复用) + CORS旁路(浏览器网络栈)
    auth = {}

    def on_request(req):
        if "queryByCondition" in req.url:
            for k in ("token", "sign", "uuid"):
                if k in req.headers:
                    auth[k] = req.headers[k]

    page.on("request", on_request)
    page._auth = auth

    def fast_handler(route, request):
        if request.headers.get("x-fast") != "1":
            route.fallback()
            return
        try:
            resp = route.fetch()
            route.fulfill(status=resp.status, headers={
                "content-type": resp.headers.get("content-type", "application/json"),
                "access-control-allow-origin": "*",
            }, body=resp.body())
        except Exception as e:
            route.fulfill(status=502, body=json.dumps({"err": str(e)}))

    page.route("**/icpproject_query/api/**", fast_handler)

    page.set_default_timeout(20000)
    page.goto(BASE_URL, wait_until="domcontentloaded", timeout=60000)
    return browser, ctx, page, responses, signals


def enrich_details(page, items):
    """对 APP/小程序 列表条目调详情接口补 serviceName/natureName(复用未消费sign)。
    失败自动重试(共3轮), 尽量消除名称缺失。"""
    if not items:
        return
    url = ("https://hlwicpfwc.miit.gov.cn/icpproject_query/api/"
           "icpAbbreviateInfo/queryDetailByAppAndMiniId")

    def fetch_one(it):
        res = page.evaluate("""
          async (a) => {
            const r = await fetch(a.url, {method:'POST',
              headers: {'Content-Type':'application/json', 'x-fast':'1',
                        'token': a.token, 'sign': a.sign, 'uuid': a.uuid},
              body: JSON.stringify({dataId: a.dataId,
                                    serviceType: a.serviceType})});
            const t = await r.text();
            try { return JSON.parse(t); } catch(e) { return null; }
          }""", {"url": url, "token": page._auth.get("token"),
                 "sign": page._auth.get("sign"),
                 "uuid": page._auth.get("uuid"),
                 "dataId": it["dataId"],
                 "serviceType": it.get("serviceType")})
        prm = (res or {}).get("params") or {}
        if prm.get("serviceName"):
            it["serviceName"] = prm["serviceName"]
        if prm.get("natureName"):
            it["natureName"] = prm["natureName"]
        return bool(prm.get("serviceName"))

    for attempt in range(3):
        missing = [it for it in items
                   if it.get("dataId") and not it.get("serviceName")]
        if not missing:
            break
        if attempt:
            time.sleep(1)
        for it in missing:
            try:
                fetch_one(it)
                time.sleep(0.3)
            except Exception:
                pass


def wait_signal(signals, n_before, timeout=25):
    deadline = time.time() + timeout
    while len(signals) == n_before and time.time() < deadline:
        time.sleep(0.3)
    return len(signals) > n_before


# ---------------------------------------------------------------- 采集
def wait_search_enabled(page, timeout=240):
    """搜索按钮被前端禁用(查询过频冷却)时, 等它解禁。"""
    btn = page.get_by_text("搜索", exact=True).first
    deadline = time.time() + timeout
    waited = 0
    while time.time() < deadline:
        try:
            if btn.is_enabled():
                return True
        except Exception:
            pass
        if waited % 30 == 0:
            print(f"    [~] 搜索按钮冷却中, 等待解禁... ({waited}s/{timeout}s)")
        time.sleep(3)
        waited += 3
    return False


def search_once(page, responses, signals, unit):
    """点一次搜索并过验证码, 返回 (ok, code, n_new_items)。"""
    if not wait_search_enabled(page):
        print("    [-] 搜索按钮长时间未解禁")
        return False, None, 0
    n_sig = len(signals)
    page.locator("input[placeholder*='ICP备案查询']").first.fill(unit)
    page.get_by_text("搜索", exact=True).first.click(timeout=15000)
    page.wait_for_timeout(2000)
    if not solve_captcha(page):
        return False, None, 0
    page.wait_for_timeout(1500)
    if not wait_signal(signals, n_sig):
        return False, None, 0
    code = signals[-1]
    return True, code, 0


def collect_tab(page, responses, signals, tab_name, unit, max_pages):
    """切到分类 tab、搜索(429退避重试)并翻页。返回 [(tab, item), ...] 或 None(失败)。"""
    try:
        page.locator(f"label:has-text('{tab_name}')").first.click(timeout=15000)
    except Exception:
        print(f"    [-] {tab_name}: 找不到分类选项")
        return []
    time.sleep(0.6)

    ok = code = None
    for attempt in range(6):
        n_resp = len(responses)
        ok, code, _ = search_once(page, responses, signals, unit)
        if not ok:
            print(f"    [-] {tab_name}: 搜索/验证码失败, 重试{attempt + 1}")
            time.sleep(5)
            continue
        if code == 429:
            wait = 20 * (attempt + 1) + random.uniform(0, 10)
            print(f"    [!] {tab_name}: 429限流, 退避{wait:.0f}s后重试")
            time.sleep(wait)
            continue
        break
    if not ok or code == 429:
        print(f"    [-] {tab_name}: 重试耗尽(最后code={code})")
        return None
    if code != 200:
        print(f"    [-] {tab_name}: 业务码{code}")
        return None

    rows = [(tab_name, it) for it in responses]
    print(f"    [+] {tab_name}: 第1页 {len(rows)} 条")

    for pno in range(2, max_pages + 1):
        try:
            nxt = page.locator("button.btn-next").first
            disabled = (nxt.get_attribute("disabled") is not None or
                        "disabled" in (nxt.get_attribute("class") or ""))
            if disabled:
                break
            n_resp = len(responses)
            n_sig = len(signals)
            for p_attempt in range(3):
                nxt.click()
                if not wait_signal(signals, n_sig):
                    break
                if signals[-1] == 429:
                    wait = 25 * (p_attempt + 1)
                    print(f"    [!] 翻页429, 退避{wait}s")
                    time.sleep(wait)
                    n_sig = len(signals) - 1  # 重试
                    continue
                break
            if len(responses) == n_resp:
                break
            rows.extend((tab_name, it) for it in responses[n_resp:])
            print(f"    [+] {tab_name}: 第{pno}页, 累计 {len(rows)} 条")
            time.sleep(1.5)
        except Exception as e:
            print(f"    [-] {tab_name}: 翻页中止({e})，保留已采 {len(rows)} 条")
            break
    return rows


def collect_unit(page, responses, signals, unit, max_pages, tabs=None,
                 budget=None):
    """采集一个单位; budget 为该单位的时间预算(秒), 超时抛异常(适配短效IP寿命)。"""
    all_rows = []
    t0 = time.time()
    for tab in (tabs or TABS):
        if budget and time.time() - t0 > budget:
            raise TimeoutError(f"单位超时({budget}s), 短效IP可能已过期")
        try:
            r = collect_tab(page, responses, signals, tab, unit, max_pages)
            if r is None:
                return None  # 任一分类彻底失败 -> 整单位进复询
            all_rows.extend(r)
        except Exception as e:
            print(f"    [-] {unit} / {tab} 异常: {e}")
            return None
        time.sleep(random.uniform(1.0, 2.0))
    return all_rows


def classify_licence(licence, tab):
    """备案号后缀为权威分类依据: 末尾A=APP, X=小程序; 其余按tab/网站。"""
    lic = (licence or "").strip()
    if lic.endswith("A"):
        return "APP"
    if lic.endswith("X"):
        return "小程序"
    return tab if (tab and tab != "综合") else "网站"


def normalize(all_rows, unit):
    """业务键去重(备案号+域名): 官网列表翻页排序不稳定会产生重叠条目,
    保留信息更全(有服务名称)的版本。"""
    best = {}
    for tab, it in all_rows or []:
        lic = (it.get("serviceLicence") or "").strip()
        dom = (it.get("domain") or "").strip()
        key = (lic, dom)
        old = best.get(key)
        if old is None or ((not old[1].get("serviceName")) and it.get("serviceName")):
            best[key] = (tab, it)
    rows = []
    for (lic, dom), (tab, it) in best.items():
        owner = (it.get("unitName") or "").strip()
        rows.append({
            "单位": unit,
            "主办单位": owner,
            "主办单位性质": (it.get("natureName") or "").strip(),
            "主体匹配": unit in owner,
            "分类": classify_licence(lic, tab),
            "名称": (it.get("serviceName") or it.get("appName")
                    or it.get("name") or "").strip(),
            "域名": dom,
            "备案号": lic,
            "主体备案号": it.get("mainLicence") or "",
            "更新时间": (it.get("updateRecordTime") or "").split(" ")[0],
        })
    return rows


def auto_report(rows, out_dir):
    """采集结束自动出 Excel 报表(根域名/小程序/APP 三子表)。"""
    try:
        if not any(r.get("域名") for r in rows):
            print("[!] 本次无域名数据(未查'网站'分类), 根域名子表将为空; "
                  "需要根域名请加 --tabs 网站")
        sys.path.insert(0, str(Path(__file__).parent))
        from make_excel import build_report
        name = f"备案资产报表_{datetime.now().strftime('%Y%m%d_%H%M')}.xlsx"
        build_report(rows, Path(out_dir) / name)
    except Exception as e:
        print(f"[-] 自动出表失败(不影响采集数据): {e}")


def root_domains(rows):
    try:
        from tldextract import extract as tld_ex
        roots = set()
        for r in rows:
            for d in r["域名"].replace("；", ";").split(";"):
                d = d.strip()
                if d:
                    e = tld_ex(d)
                    if e.domain:
                        roots.add(f"{e.domain}.{e.suffix}")
        return roots
    except ImportError:
        return {r["域名"] for r in rows if r["域名"]}


# ---------------------------------------------------------------- 单单位
def run_single(args):
    out_dir = Path(args.out)
    out_dir.mkdir(parents=True, exist_ok=True)
    stamp = datetime.now().strftime("%Y%m%d_%H%M%S")

    with sync_playwright() as p:
        proxy = args.pool.next() if args.pool else None
        if proxy:
            print(f"[*] 使用代理: {proxy}")
        browser, ctx, page, responses, signals = open_ready_page(p, args.headed, proxy)
        try:
            page.locator("input[placeholder*='ICP备案查询']").first.wait_for(
                state="visible", timeout=90000)
        except Exception:
            page.screenshot(path=str(out_dir / f"fail_{stamp}.png"))
            print("[-] 页面未加载，已截图")
            browser.close()
            sys.exit(2)

        print(f"[*] 开始采集: {args.unit}")
        all_rows = collect_unit(page, responses, signals, args.unit,
                                args.max_pages, tabs=args.tabs)
        browser.close()

    rows = normalize(all_rows, args.unit)
    if not rows:
        print("[-] 未采集到数据")
        sys.exit(1)
    json_path = out_dir / f"{args.unit}_{stamp}.json"
    csv_path = out_dir / f"{args.unit}_{stamp}.csv"
    json_path.write_text(json.dumps(rows, ensure_ascii=False, indent=2), encoding="utf-8")
    with open(csv_path, "w", newline="", encoding="utf-8-sig") as f:
        w = csv.DictWriter(f, fieldnames=rows[0].keys())
        w.writeheader()
        w.writerows(rows)
    roots = root_domains(rows)
    print(f"\n=== {args.unit}: {len(rows)} 条备案记录, {len(roots)} 个根域名 ===")
    for r in sorted(roots):
        print("  " + r)
    print(f"\n[*] JSON: {json_path}\n[*] CSV : {csv_path}")
    auto_report(rows, out_dir)


# ---------------------------------------------------------------- 批量
def run_batch(args):
    units = [u.strip() for u in Path(args.batch).read_text(
        encoding="utf-8-sig").splitlines() if u.strip()]
    out_dir = Path(args.out)
    out_dir.mkdir(parents=True, exist_ok=True)
    ckpt = out_dir / "batch_done.txt"
    results_f = out_dir / "batch_results.jsonl"
    summary_f = out_dir / "batch_summary.json"
    done = set(ckpt.read_text(encoding="utf-8").splitlines()) if ckpt.exists() else set()
    print(f"[*] 批量模式: 共 {len(units)} 家, 已完成 {len(done & set(units))} 家")

    t0 = time.time()

    def new_session(p, host_browser, unit=None, tab=None):
        """在共享浏览器上开新 context 会话(带独立代理)。
        unit+tab 非空: 首页选分类后直接搜索该单位, 一次会话完成该分类查询
        (适配短效IP: 全程约30秒, 远小于1分钟寿命)。"""
        for attempt in range(3):
            proxy = args.pool.next() if args.pool else None
            ctx = None
            try:
                _, ctx, page, responses, signals = open_ready_page(
                    p, args.headed, proxy, shared_browser=host_browser)
                page.locator("input[placeholder*='ICP备案查询']").first.wait_for(
                    state="visible", timeout=45000)
            except Exception as e:
                if ctx:
                    try:
                        ctx.close()
                    except Exception:
                        pass
                if proxy:
                    args.pool.mark_bad(proxy, f"连接失败 {str(e)[:40]}")
                    continue
                print(f"[-] 页面加载失败(直连): {str(e)[:60]}")
                return None
            if unit is None:
                print(f"[+] 会话就绪{' (代理: ' + proxy + ')' if proxy else ''}")
                return ctx, page, responses, signals
            # 首页选分类(网站/APP/小程序/快应用)后直接搜索 = 该分类一次查询
            n_sig = len(signals)
            try:
                if tab and tab != "网站":
                    page.locator(
                        f"[role='radio']:has-text('{tab}')").first.click(timeout=10000)
                    page.wait_for_timeout(500)
                page.locator("input[placeholder*='ICP备案查询']").first.fill(unit)
                page.get_by_text("搜索", exact=True).first.click(timeout=15000)
                page.wait_for_timeout(2000)
                if not solve_captcha(page, max_retry=8):
                    raise TimeoutError("验证码未过")
                page.wait_for_timeout(1500)
                if not wait_signal(signals, n_sig, timeout=25):
                    raise TimeoutError("查询响应未到")
                if signals[-1] == 429:
                    print("    [!] 429限流, 该IP作废换新")
                    try:
                        ctx.close()
                    except Exception:
                        pass
                    continue
                if signals[-1] != 200:
                    raise TimeoutError(f"业务码{signals[-1]}")
                # 翻页: 记录数超过本页(10条)时继续采, 防大户数据缺失
                # 每页采完立即补详情名称(用当页查询的新鲜sign)
                for _ in range(12):
                    if tab in ("APP", "小程序", "快应用"):
                        enrich_details(page, responses)
                    total = getattr(page, "_last_total", 0) or 0
                    if not responses or len(responses) >= total:
                        break
                    nxt = page.locator("button.btn-next").first
                    try:
                        if (nxt.get_attribute("disabled") is not None or
                                "disabled" in (nxt.get_attribute("class") or "")):
                            break
                        n0 = len(responses)
                        nxt.click()
                        deadline = time.time() + 12
                        while len(responses) == n0 and time.time() < deadline:
                            page.wait_for_timeout(300)
                        if len(responses) == n0:
                            break
                        print(f"    [+] 翻页成功: 累计 {len(responses)}条")
                    except Exception:
                        break
                print(f"[+] {tab}查询完成{' (代理: ' + proxy + ')' if proxy else ''} "
                      f"{len(responses)}条")
                return ctx, page, responses, signals
            except Exception as e:
                print(f"    [-] 搜索失败: {str(e)[:50]}, 换IP重试")
                try:
                    ctx.close()
                except Exception:
                    pass
                continue
        return None

    def process(units_todo, label):
        stats, zero = [], []
        ctx = None
        host_browser = None
        n_in_session = 0
        try:
            host_browser = p.chromium.launch(
                headless=not args.headed,  # 默认无头; --headed 才显示窗口
                args=["--disable-blink-features=AutomationControlled"])
            for i, unit in enumerate(units_todo, 1):
                if ctx is None or n_in_session >= args.session_units:
                    if ctx:
                        try:
                            ctx.close()
                        except Exception:
                            pass
                        time.sleep(1)
                    print(f"[*] 开新会话 (剩 {len(units_todo) - i + 1} 家)")
                    sess = new_session(p, host_browser)
                    if sess is None:
                        print("[-] 会话建立失败，中止本批(重跑可续)")
                        break
                    ctx, page, responses, signals = sess
                    n_in_session = 0
                n_in_session += 1
                print(f"\n[{label} {i}/{len(units_todo)}] {unit}")
                if args.per_tab:
                    # 每分类独立会话(独立IP): 首页选分类后一次搜索即该分类数据, 无跨tab污染
                    unit_rows = []
                    tab_fail = False
                    for tab in args.tabs:
                        if ctx:
                            try:
                                ctx.close()
                            except Exception:
                                pass
                            ctx = None
                        sess = new_session(p, host_browser, unit, tab)
                        if sess is None:
                            tab_fail = True
                            break
                        ctx, page, responses, signals = sess
                        if tab in ("APP", "小程序", "快应用"):
                            enrich_details(page, responses)
                        unit_rows += [(tab, it) for it in responses]
                        responses.clear()
                        time.sleep(random.uniform(0.5, 1.5))
                    if ctx:
                        try:
                            ctx.close()
                        except Exception:
                            pass
                        ctx = None
                    if tab_fail:
                        zero.append(unit)
                        continue
                    rows = normalize(unit_rows, unit)
                    n_dom = len({r['域名'] for r in rows if r['域名']})
                    stats.append({"单位": unit, "记录数": len(rows),
                                  "域名数": n_dom,
                                  "根域名数": len(root_domains(rows))})
                    with open(results_f, "a", encoding="utf-8") as f:
                        for r in rows:
                            f.write(json.dumps(r, ensure_ascii=False) + "\n")
                    with open(ckpt, "a", encoding="utf-8") as f:
                        f.write(unit + "\n")
                    if not rows:
                        zero.append(unit)
                    print(f"    => 记录 {len(rows)} 条 / 域名 {n_dom} 个")
                    continue
                try:
                    raw = collect_unit(page, responses, signals, unit,
                                       args.max_pages, tabs=args.tabs,
                                       budget=args.unit_budget)
                    if raw is None:
                        print("    [!] 采集失败(限流/验证码), 进复询")
                        zero.append(unit)
                        continue
                    rows = normalize(raw, unit)
                except Exception as e:
                    print(f"    [-] {unit} 整体异常: {e}")
                    zero.append(unit)
                    continue
                n_dom = len({r['域名'] for r in rows if r['域名']})
                stats.append({"单位": unit, "记录数": len(rows), "域名数": n_dom,
                              "根域名数": len(root_domains(rows))})
                with open(results_f, "a", encoding="utf-8") as f:
                    for r in rows:
                        f.write(json.dumps(r, ensure_ascii=False) + "\n")
                with open(ckpt, "a", encoding="utf-8") as f:
                    f.write(unit + "\n")
                if not rows:
                    zero.append(unit)  # 0条也进复询确认
                print(f"    => 记录 {len(rows)} 条 / 域名 {n_dom} 个")
                time.sleep(random.uniform(1, 2))  # 每家已换IP, 短间隔即可
        finally:
            if ctx:
                ctx.close()
            if host_browser:
                host_browser.close()
        return stats, zero

    stats, zero_all = [], []
    with sync_playwright() as p:
        pending = [u for u in units if u not in done]
        s1, z1 = process(pending, "主轮")
        stats += s1
        zero_all = list(dict.fromkeys(z1))  # 主轮中 0条/失败 的单位
        # 复询轮: 0条/失败单位换新会话确认
        for attempt in range(2):
            if not zero_all:
                break
            print(f"\n=== 复询轮 {attempt + 1}: {len(zero_all)} 家 ===")
            done -= set(zero_all)
            s2, z2 = process(zero_all, f"复询{attempt + 1}")
            stats += s2
            ok_now = {x["单位"] for x in s2 if x["记录数"] > 0}
            fail_now = {x["单位"] for x in s2 if x["记录数"] == 0}
            zero_all = [u for u in zero_all
                        if u not in ok_now and (u in fail_now or u not in
                                                {y["单位"] for y in s2})]

    # 汇总(同一单位取最后一次结果)
    final = {}
    for s in stats:
        final[s["单位"]] = s
    with_results = [s for s in final.values() if s["记录数"] > 0]
    roots_all = root_domains(
        [json.loads(l) for l in results_f.read_text(encoding="utf-8").splitlines()]
        if results_f.exists() else [])
    summary = {
        "时间": datetime.now().isoformat(),
        "单位总数": len(units),
        "完成": len(final),
        "有备案记录的单位": len(with_results),
        "总记录数": sum(s["记录数"] for s in final.values()),
        "总根域名数": len(roots_all),
        "零记录/未确认": zero_all,
        "各单位明细": list(final.values()),
    }
    summary_f.write_text(json.dumps(summary, ensure_ascii=False, indent=2),
                         encoding="utf-8")
    print(f"\n=== 批量完成: {len(final)} 家, {len(with_results)} 家有记录, "
          f"共 {sum(s['记录数'] for s in final.values())} 条, "
          f"根域名 {len(roots_all)} 个, 用时 {time.time()-t0:.0f}s ===")
    if zero_all:
        print(f"[-] 仍为0/未确认 {len(zero_all)} 家(重跑可续)")
    print(f"[*] 明细: {results_f}\n[*] 汇总: {summary_f}")
    # 自动出表: 只取本次名单内单位的记录(排除输出目录里历史运行残留)
    try:
        unit_set = set(units)
        all_rows = [json.loads(l) for l in
                    results_f.read_text(encoding="utf-8").splitlines() if l.strip()]
        all_rows = [r for r in all_rows if r.get("单位") in unit_set]
        if all_rows:
            auto_report(all_rows, out_dir)
    except Exception:
        pass


def load_config():
    """读取同目录 config.json 作为默认值(代理API/批量默认参数), 命令行参数优先。"""
    cfg_path = Path(__file__).with_name("config.json")
    if not cfg_path.exists():
        return {}
    try:
        return json.loads(cfg_path.read_text(encoding="utf-8-sig"))
    except Exception as e:
        print(f"[!] config.json 解析失败(忽略): {e}")
        return {}


def main():
    cfg = load_config()
    dft = cfg.get("batch_defaults", {}) if isinstance(cfg, dict) else {}

    ap = argparse.ArgumentParser(description="工信部备案资产收集 (仅用于授权 SRC 测试)")
    ap.add_argument("unit", nargs="?", help="主办单位名称(建议工商全称)")
    ap.add_argument("--batch", help="批量模式: 单位名单文件(每行一个)")
    ap.add_argument("--headed", action="store_true", help="显示浏览器窗口")
    ap.add_argument("--out", default=dft.get("out", "output"), help="输出目录")
    ap.add_argument("--max-pages", type=int,
                    default=dft.get("max_pages", 50),
                    help="每分类最多翻页数(每页10条)")
    ap.add_argument("--tabs", default=dft.get("tabs", ",".join(TABS)),
                    help="要采集的分类, 逗号分隔(网站,APP,小程序,快应用)")
    ap.add_argument("--proxy", help="单个代理(http://host:port 或 socks5://...), 隧道代理填入口即可")
    ap.add_argument("--proxy-file", help="代理池文件, 每行一条代理, 会话间自动轮换/淘汰")
    ap.add_argument("--proxy-url", default=cfg.get("proxy_url"),
                    help="提取API链接(短效代理); 默认取 config.json")
    ap.add_argument("--session-units", type=int,
                    default=dft.get("session_units", 12),
                    help="每个会话处理的单位数; 短效IP(1分钟)代理建议设 1")
    ap.add_argument("--unit-budget", type=int,
                    default=dft.get("unit_budget", 55),
                    help="每单位采集时限(秒), 需小于短效IP剩余寿命, 超时进复询")
    per_tab_dft = bool(dft.get("per_tab", False))
    ap.add_argument("--per-tab", action="store_true", default=per_tab_dft,
                    help="每分类独立会话(独立IP), 首页选分类直查; 短效代理推荐")
    args = ap.parse_args()
    if args.proxy_url:
        print("[*] 已加载 config.json 代理配置"
              + ("(命令行覆盖)" if "--proxy-url" in sys.argv else ""))
    if args.per_tab != per_tab_dft or per_tab_dft:
        pass  # 默认值已从配置生效
    args.tabs = [t.strip() for t in args.tabs.split(",") if t.strip()]
    pool_list = []
    if args.proxy:
        pool_list.append(args.proxy)
    if args.proxy_file:
        pool_list += [l.strip() for l in Path(args.proxy_file).read_text(
            encoding="utf-8-sig").splitlines() if l.strip()]
    args.pool = (ProxyPool(pool_list, api_url=args.proxy_url)
                 if (pool_list or args.proxy_url) else None)
    if args.pool:
        print(f"[*] 代理池: "
              f"{'提取API动态模式' if args.proxy_url else f'{len(args.pool.all)} 个出口'}")
    if args.batch:
        run_batch(args)
    elif args.unit:
        run_single(args)
    else:
        ap.print_help()


if __name__ == "__main__":
    main()
