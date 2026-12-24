# -*- coding: utf-8 -*-
"""
equity_recon - 爱企查股权穿透 / 子公司关系收集工具
输入单位名称, 自动查询 aiqicha.baidu.com 的 对外投资/股东/工商 数据,
向下穿透 N 层控股子公司, 或向上追溯股权链, 输出 Excel 报表。
仅用于授权安全测试的信息收集。

用法:
    py equity_recon.py --batch units.txt                  # 向下穿透(默认, 参数读 config)
    py equity_recon.py "某物流集团控股股份有限公司"              # 单单位
    py equity_recon.py --batch units.txt -m up            # 向上查股权链
    py equity_recon.py --batch units.txt --depth 2 --min-ratio 100

前置条件(必须):
    config.json 的 cookie 填入爱企查登录 Cookie(百度账号登录 aiqicha.baidu.com
    后 F12 -> 网络 -> 任一请求 -> 复制 Cookie 整串)。匿名访问会被百度安全验证拦截。

数据通道(2026-09 实测, 非VIP登录态):
    - stockchart/stockchartAjax?pid=&drill=0   股权结构图数据:
        investRecordData  对外投资列表(pid/entName/regRate/regCapital, 单次上限200条)
        shareholdersData  股东列表(name/pid/subRate/subMoney, 单次25条)
    - detail/basicAllDataAjax?pid=             工商聚合:
        basicData         统一社会信用代码/法人/经营状态/注册资本/行业等
        shareholdersData  股东列表(10条, 叶子节点兜底用)
    - detail/holdsAjax, benefitPersonAjax, suspectedRelationshipAjax:
        非VIP返回空列表(limitForward锁), 不可用
    - /s/advanceFilter/filterListAjax 搜索: 重放为空 -> 名称解析走 Bing 兜底
    - 所有 detail XHR 需 Ymg_ssr 签名头: Playwright 预热一次从实测流量收割,
      之后 requests 重放(签名会话内稳定, 实测可用)

断点续跑: 每公司采集结果即时落盘 jsonl; 重跑同 --out 先重放已存数据重建队列, 只补缺口。
"""
import argparse
import json
import random
import re
import sys
import time
from collections import deque
from datetime import datetime
from pathlib import Path
from urllib.parse import quote

import requests
from playwright.sync_api import sync_playwright

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
sys.stderr.reconfigure(encoding="utf-8", errors="replace")

ROOT = Path(__file__).parent
UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
      "(KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36")
BASE = "https://aiqicha.baidu.com"

STEALTH_JS = """
Object.defineProperty(navigator, 'webdriver', {get: () => undefined});
window.chrome = window.chrome || {runtime: {}};
Object.defineProperty(navigator, 'languages', {get: () => ['zh-CN','zh','en']});
Object.defineProperty(navigator, 'plugins', {get: () => [1,2,3,4,5]});
"""

CAPTCHA_MARK = ("百度安全验证", "wappass.baidu.com/static/captcha")

# 响应字段的自适应候选(字段名可能变, 逐个试)
NAME_KEYS = ("entName", "entname", "name", "companyName")
PID_KEYS = ("pid", "entId", "id", "companyId")
RATIO_KEYS = ("regRate", "subRate", "investRate", "ratio", "subscribedRatio")
PERSON_KEYS = ("legalPerson", "legalPersonName", "personName")
CAP_KEYS = ("regCapital", "regCap", "capital")
STATUS_KEYS = ("openStatus", "status", "entStatus")

# basicData 需要落盘的字段(减小 jsonl 体积)
BASIC_FIELDS = ("entName", "openStatus", "entType", "unifiedCode", "legalPerson",
                "regCapital", "paidinCapital", "industry", "district",
                "startDate", "prevEntName")


def pick(d, keys, default=None):
    """多候选字段名取值(大小写不敏感)"""
    if not isinstance(d, dict):
        return default
    low = {str(k).lower(): v for k, v in d.items()}
    for k in keys:
        if k.lower() in low and low[k.lower()] not in (None, ""):
            return low[k.lower()]
    return default


def parse_ratio(v):
    """"55.66%"|"55.66"|"" -> float|None"""
    if v is None:
        return None
    m = re.search(r"(\d+(?:\.\d+)?)", str(v))
    return float(m.group(1)) if m else None


def now():
    return datetime.now().strftime("%H:%M:%S")


def log(msg):
    print(f"[{now()}] {msg}", flush=True)


def load_config():
    return json.loads((ROOT / "config.json").read_text(encoding="utf-8"))


def excluded_by_status(status, patterns):
    s = str(status or "")
    return any(p and p in s for p in patterns)


def iter_companies(items):
    """投资/股东条目 -> (pid, 名称, 原始条目); 无 pid 的(自然人/境外)pid=''"""
    for it in items or []:
        if not isinstance(it, dict):
            continue
        pid = str(pick(it, PID_KEYS, "") or "")
        name = pick(it, NAME_KEYS, "")
        if name:
            yield pid, name, it


# ================================================================ 采集客户端
class AiqichaClient:
    """爱企查客户端: Playwright 预热收割 Cookie/Ymg_ssr + requests 重放。
    重放失效(被拦/非JSON/业务失败码)返回 None, 连续失败达阈值停机提示换令牌。"""

    def __init__(self, cfg, out_dir):
        self.cfg = cfg
        self.tokens_path = out_dir / "tokens.json"
        self.tokens = None
        self.session = requests.Session()
        self.session.headers.update({
            "User-Agent": UA, "Accept": "application/json, text/plain, */*",
            "X-Requested-With": "XMLHttpRequest",
            "Origin": BASE, "Referer": BASE + "/",
        })
        self.fail_streak = 0
        self.last_captcha_url = ""

    # ---------------- 预热与收割 ----------------
    def warm_up(self, sample_pid=None):
        """Playwright 真实浏览器: 登录态打开详情页一次, 从 XHR 收割
        Cookie / Ymg_ssr (详情页加载即触发 navigationListAjax 等带签名请求)。"""
        log("浏览器预热: 收割 Cookie / Ymg_ssr ...")
        cfg = self.cfg
        ymg = None

        def on_request(req):
            nonlocal ymg
            if ymg is None and "aiqicha.baidu.com" in req.url:
                for k, v in req.headers.items():
                    if k.lower() == "ymg_ssr" and v:
                        ymg = v

        with sync_playwright() as pw:
            launch = {"headless": not cfg.get("headed", False)}
            if cfg.get("use_edge"):
                launch = {"channel": "msedge", **launch}
            browser = pw.chromium.launch(**launch)
            try:
                ctx = browser.new_context(user_agent=UA, locale="zh-CN",
                                          viewport={"width": 1440, "height": 900})
                raw = (cfg.get("cookie") or "").strip()
                for part in raw.split(";"):
                    if "=" in part:
                        k, v = part.strip().split("=", 1)
                        if k and v:
                            ctx.add_cookies([{"name": k, "value": v,
                                              "domain": ".baidu.com",
                                              "path": "/"}])
                page = ctx.new_page()
                page.add_init_script(STEALTH_JS)
                page.on("request", on_request)

                page.goto(BASE + "/", wait_until="domcontentloaded", timeout=45000)
                page.wait_for_timeout(3000)
                if "百度安全验证" in page.content():
                    log("!! 预热即触发安全验证: Cookie 无效或已过期, 请重新获取")
                    raise SystemExit(2)

                # 找一个详情页打开(预热签名请求)
                if sample_pid:
                    detail_url = f"{BASE}/company_detail_{sample_pid}"
                else:
                    href = None
                    for _ in range(3):
                        href = page.evaluate("""() => {
                            for (const a of document.querySelectorAll(
                                    'a[href*="company_detail_"]'))
                                return a.getAttribute('href');
                            return null;
                        }""")
                        if href:
                            break
                        page.wait_for_timeout(4000)
                    if not href:
                        page.goto(BASE + "/s?q=" + quote("中国石油天然气集团有限公司"),
                                  wait_until="domcontentloaded", timeout=45000)
                        page.wait_for_timeout(5000)
                        if "百度安全验证" in page.content():
                            log("!! 搜索页触发安全验证: Cookie 无效")
                            raise SystemExit(2)
                        href = page.evaluate("""() => {
                            for (const a of document.querySelectorAll(
                                    'a[href*="company_detail_"]'))
                                return a.getAttribute('href');
                            return null;
                        }""")
                    if not href:
                        log("!! 未找到公司链接, 无法预热 (可 --re-warm 换 sample 重试)")
                        raise SystemExit(2)
                    detail_url = BASE + href if href.startswith("/") else href
                log(f"  预热详情页: {detail_url}")
                page.goto(detail_url, wait_until="domcontentloaded", timeout=45000)
                for _ in range(6):
                    if ymg:
                        break
                    page.wait_for_timeout(3000)

                cookies = {c["name"]: c["value"] for c in ctx.cookies()}
                self.tokens = {
                    "harvested_at": datetime.now().isoformat(timespec="seconds"),
                    "cookie": "; ".join(f"{k}={v}" for k, v in cookies.items()),
                    "ymg_ssr": ymg or "",
                }
                self.tokens_path.write_text(
                    json.dumps(self.tokens, ensure_ascii=False, indent=1),
                    encoding="utf-8")
                log(f"  收割完成: cookie {len(cookies)} 项 | ymg_ssr "
                    f"{'OK' if ymg else '缺失'}")
                return bool(ymg)
            finally:
                browser.close()

    def ensure_tokens(self, sample_pid=None):
        if self.tokens:
            return True
        if self.tokens_path.exists():
            self.tokens = json.loads(self.tokens_path.read_text(encoding="utf-8"))
            log(f"复用已收割令牌({self.tokens.get('harvested_at', '')})")
            return True
        return self.warm_up(sample_pid)

    # ---------------- 请求执行 ----------------
    def _headers(self, pid=None):
        t = self.tokens or {}
        h = {"Cookie": t.get("cookie") or self.cfg.get("cookie", "")}
        if t.get("ymg_ssr"):
            h["Ymg_ssr"] = t["ymg_ssr"]
        if pid:
            src = f"{BASE}/company_detail_{pid}"
            h["Zx-Open-Url"] = src
            h["Referer"] = src
        return h

    def get_json(self, url, pid=None):
        """requests 重放. 返回: dict=成功 | None=普通失败 | 'CAPTCHA'=触发安全验证"""
        try:
            r = self.session.get(url, headers=self._headers(pid), timeout=25)
            if r.status_code != 200:
                return None
            text = r.text
            if not text.strip():
                return None
            try:
                data = json.loads(text)
            except Exception:
                if any(m in text[:600] for m in CAPTCHA_MARK):
                    self.last_captcha_url = ""
                    return "CAPTCHA"
                return None
            if isinstance(data, dict):
                st = data.get("status")
                if st == -14 or "wappass.baidu.com" in str(data.get("msg", "")):
                    self.last_captcha_url = data.get("msg", "")
                    return "CAPTCHA"
                if st not in (0, "0", None, 200):
                    return None
            return data
        except Exception:
            return None

    def solve_captcha_interactive(self):
        """弹出浏览器让用户手动完成旋转滑块验证(最多3轮), 完成后收割新令牌。
        关键: 验证窗口必须用【被封锁的那个会话】的 Cookie 打开, 否则解了不生效。"""
        for round_no in range(1, 4):
            if self._solve_captcha_once(round_no):
                return True
        log("!! 3轮验证均未生效。账号可能被风控盯紧了, 建议:")
        log("   1) 等 2-24 小时后重试(数据已落盘, 重跑续传)")
        log("   2) 或换一个百度小号重新登录爱企查, 更新 config.json 的 cookie")
        return False

    def _solve_captcha_once(self, round_no):
        url = self.last_captcha_url or "https://aiqicha.baidu.com/"
        log(f"!! 触发百度安全验证(旋转滑块)。弹出浏览器窗口(第{round_no}/3轮),")
        log("   请手动拖动滑块使图片转正; 完成后工具自动检测并继续。")
        ymg = None
        unblocked = [False]

        def on_request(req):
            nonlocal ymg
            if ymg is None and "aiqicha.baidu.com" in req.url:
                for k, v in req.headers.items():
                    if k.lower() == "ymg_ssr" and v:
                        ymg = v

        def on_response(resp):
            if not unblocked[0] and "aiqicha.baidu.com" in resp.url:
                try:
                    if '"status":0' in resp.text()[:300]:
                        unblocked[0] = True
                except Exception:
                    pass

        try:
            with sync_playwright() as pw:
                browser = pw.chromium.launch(headless=False)   # 必须有头
                try:
                    ctx = browser.new_context(user_agent=UA, locale="zh-CN",
                                              viewport={"width": 1280,
                                                        "height": 800})
                    # 关键: 用被封锁会话(令牌)的cookie, 而不是config原始cookie
                    raw = ((self.tokens or {}).get("cookie")
                           or self.cfg.get("cookie") or "").strip()
                    for part in raw.split(";"):
                        if "=" in part:
                            k, v = part.strip().split("=", 1)
                            if k and v:
                                ctx.add_cookies([{"name": k, "value": v,
                                                  "domain": ".baidu.com",
                                                  "path": "/"}])
                    page = ctx.new_page()
                    page.add_init_script(STEALTH_JS)
                    page.on("request", on_request)
                    page.on("response", on_response)
                    page.goto(url, wait_until="domcontentloaded", timeout=45000)
                    # 等用户完成拖动(跳离 wappass)
                    left = False
                    deadline = time.time() + 300
                    while time.time() < deadline:
                        page.wait_for_timeout(2000)
                        if "wappass.baidu.com" not in page.url:
                            left = True
                            break
                    if not left:
                        log("  本轮5分钟未完成, 窗口关闭。")
                        return False
                    # 跳回爱企查后再观察: 若又被弹回 wappass 则本轮失败
                    page.wait_for_timeout(4000)
                    if "wappass.baidu.com" in page.url:
                        log("  验证后又被弹回(未生效), 可再试一轮。")
                        return False
                    # 打开/刷新详情页, 触发真实业务XHR确认解锁并收割新签名
                    try:
                        m = re.search(r"company_detail_(\d+)", page.url)
                        target = (f"{BASE}/company_detail_{m.group(1)}" if m
                                  else BASE + "/")
                        if page.url.split("?")[0] != target:
                            page.goto(target, wait_until="domcontentloaded",
                                      timeout=45000)
                        else:
                            page.reload(wait_until="domcontentloaded")
                        for _ in range(10):
                            if unblocked[0] and ymg:
                                break
                            page.wait_for_timeout(2000)
                    except Exception:
                        pass
                    if not unblocked[0]:
                        log("  验证后业务请求仍未通过, 本轮失败。")
                        return False
                    cookies = {c["name"]: c["value"] for c in ctx.cookies()}
                    self.tokens = {
                        "harvested_at": datetime.now().isoformat(
                            timespec="seconds"),
                        "cookie": "; ".join(f"{k}={v}"
                                            for k, v in cookies.items()),
                        "ymg_ssr": ymg or (self.tokens or {}).get("ymg_ssr", ""),
                    }
                    self.tokens_path.write_text(json.dumps(
                        self.tokens, ensure_ascii=False, indent=1),
                        encoding="utf-8")
                    log(f"  验证生效, 新令牌已收割: cookie {len(cookies)} 项 | "
                        f"ymg_ssr {'OK' if ymg else '沿用旧值'}")
                    return True
                finally:
                    browser.close()
        except Exception as e:
            log(f"  验证流程异常: {e}")
            return False

    def _interval(self):
        a, b = self.cfg.get("request_interval", [3, 6])
        return random.uniform(float(a), float(b))

    def note_fail(self):
        self.fail_streak += 1
        if self.fail_streak >= 16:
            log("!! 连续多轮重放失败: 疑似账号级限流或令牌失效。\n"
                "    建议: 等 10-30 分钟后 --re-warm 重试; 仍不行则更新 cookie")
            raise SystemExit(3)

    def note_ok(self):
        self.fail_streak = 0

    # ---------------- 业务查询 ----------------
    def search(self, name):
        """名称 -> 企业主档 {pid, entName, ...}; 重放搜索不可用, 直接 Bing 兜底"""
        url = (f"{BASE}/s/advanceFilter/filterListAjax?"
               f"q={quote(name)}&p=1&s=10&t=0")
        data = self.get_json(url)
        if data == "CAPTCHA":
            self._get_with_retry(url)      # 走人工验证+重试
            data = self.get_json(url)
        if isinstance(data, dict):
            stack, seen = [data], set()
            while stack:
                cur = stack.pop()
                if id(cur) in seen:
                    continue
                seen.add(id(cur))
                if isinstance(cur, list) and cur and isinstance(cur[0], dict):
                    for row in cur:
                        if str(pick(row, NAME_KEYS, "")).strip() == name.strip():
                            self.note_ok()
                            return {"pid": str(pick(row, PID_KEYS, "")),
                                    "entName": pick(row, NAME_KEYS, ""),
                                    "legalPerson": pick(row, PERSON_KEYS, ""),
                                    "regCap": pick(row, CAP_KEYS, ""),
                                    "openStatus": pick(row, STATUS_KEYS, "")}
                elif isinstance(cur, dict):
                    stack.extend(cur.values())
        self.note_fail()
        return self._bing_search(name)

    def _bing_search(self, name):
        """Bing 解析 pid (爱企查搜索接口不可用时的名称->pid 通道)"""
        try:
            with sync_playwright() as pw:
                b = pw.chromium.launch(headless=not self.cfg.get("headed", False))
                pg = b.new_context(user_agent=UA, locale="zh-CN").new_page()
                pg.goto("https://www.bing.com/search?q=" +
                        quote(f"site:aiqicha.baidu.com {name}"),
                        wait_until="domcontentloaded", timeout=45000)
                pg.wait_for_timeout(4000)
                href = pg.evaluate("""() => {
                    for (const a of document.querySelectorAll(
                            'a[href*="company_detail_"]'))
                        return a.href;
                    return null;
                }""")
                b.close()
            m = re.search(r"company_detail_(\d+)", href or "")
            if m:
                return {"pid": m.group(1), "entName": name, "legalPerson": "",
                        "regCap": "", "openStatus": "", "via": "bing"}
            return None
        except Exception as e:
            log(f"  Bing 兜底失败: {e}")
            return None

    def stockchart(self, pid):
        """股权结构图数据: -> (invest_items, holder_items, total, truncated)
        失败(限流/被拦)自动退避重试"""
        self.ensure_tokens(pid)
        url = f"{BASE}/stockchart/stockchartAjax?pid={pid}&drill=0"
        data = self._get_with_retry(url, pid)
        if data is None:
            return [], [], None, False
        d = data.get("data") or {}
        inv = d.get("investRecordData") or {}
        holders = d.get("shareholdersData") or {}
        items = inv.get("list") or []
        total = inv.get("total")
        truncated = bool(total and len(items) < int(total))   # 单次上限200
        return items, (holders.get("list") or []), total, truncated

    def basic(self, pid):
        """工商聚合: -> (basic_subset, holder_items)  holders为10条兜底版
        失败(限流/被拦)自动退避重试"""
        self.ensure_tokens(pid)
        url = f"{BASE}/detail/basicAllDataAjax?pid={pid}"
        data = self._get_with_retry(url, pid)
        if data is None:
            return None, []
        d = data.get("data") or {}
        bd = d.get("basicData") or {}
        basic = {k: bd.get(k, "") for k in BASIC_FIELDS}
        holders = ((d.get("shareholdersData") or {}).get("list")) or []
        return basic, holders

    def _get_with_retry(self, url, pid=None):
        """限流退避重试: 普通失败等 30/60s 再试; 安全验证(-14)走人工辅助。
        全败返回 None"""
        for attempt in range(4):
            data = self.get_json(url, pid=pid)
            if isinstance(data, dict):
                self.note_ok()
                return data
            if data == "CAPTCHA":
                # -14 不做退避重试(无效且可能加重), 直接人工验证或退出
                if self.cfg.get("captcha_manual", True):
                    if not self.solve_captcha_interactive():
                        raise SystemExit(4)
                    continue          # 新令牌重试
                log("!! 触发安全验证且未开人工辅助(captcha_manual=false), 退出。\n"
                    "    建议等 30 分钟后重跑, 或在 config 开启 captcha_manual")
                raise SystemExit(4)
            self.note_fail()
            if attempt < 3:
                wait = 30 * (attempt + 1)
                log(f"  请求失败(第{attempt + 1}次), 退避 {wait}s: "
                    f"{url.split('?')[0].split('/')[-1]}")
                time.sleep(wait)
        return None


# ================================================================ 断点存储
class Store:
    """jsonl 追加式断点存储. 重跑时载入已存记录, 供引擎重建任务队列跳过已采."""

    def __init__(self, out_dir):
        self.path = out_dir / "collect.jsonl"
        self.by_key = {}
        if self.path.exists():
            for line in self.path.read_text(encoding="utf-8").splitlines():
                try:
                    rec = json.loads(line)
                    k = rec.get("key")
                    if k:
                        self.by_key[k] = rec
                except Exception:
                    pass

    def has(self, key):
        return key in self.by_key

    def get(self, key):
        return self.by_key.get(key)

    def write(self, rec):
        rec["ts"] = datetime.now().isoformat(timespec="seconds")
        with self.path.open("a", encoding="utf-8") as f:
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
        self.by_key[rec["key"]] = rec


# ================================================================ 穿透引擎
class Engine:
    def __init__(self, client, cfg, store):
        self.c = client
        self.s = store
        self.cfg = cfg
        self.depth = int(cfg.get("depth", 3))
        self.min_ratio = float(cfg.get("min_ratio", 50.0))
        self.keep_unknown = bool(cfg.get("keep_unknown_ratio", False))
        self.ex_status = cfg.get("exclude_status", ["注销", "吊销"])
        self.limit = int(cfg.get("limit", 0))       # 0=不限, 调试用
        self._expanded = 0
        self._basic_fail = 0                        # 连续basic失败计数
        # basicAllDataAjax 只采前 N 层(根=0): 大幅降请求量, 深层缺信用代码/法人
        self.basic_levels = int(cfg.get("basic_levels", 999))

    # ------- 带断点的原子操作 -------
    def resolve(self, name):
        key = f"search:{name}"
        if self.s.has(key):
            return (self.s.get(key) or {}).get("hit")
        comp = self.c.search(name)
        self.s.write({"key": key, "kind": "search", "q": name, "hit": comp})
        return comp

    def fetch_stockchart(self, pid):
        """一次调用拿 invest+holder; 断点化. -> (items,total,truncated)"""
        key = f"invest:{pid}"
        if self.s.has(key):
            rec = self.s.get(key)
            holders = (self.s.get(f"holder:{pid}") or {}).get("items") or []
            return (rec.get("items") or [], rec.get("total"),
                    bool(rec.get("truncated")), holders)
        if self.limit and self._expanded >= self.limit:
            return None, None, False, []
        self._expanded += 1
        items, holders, total, truncated = self.c.stockchart(pid)
        self.s.write({"key": key, "kind": "invest", "pid": pid, "total": total,
                      "truncated": truncated, "items": items})
        if holders and not self.s.has(f"holder:{pid}"):
            self.s.write({"key": f"holder:{pid}", "kind": "holder", "pid": pid,
                          "items": holders, "src": "stockchart"})
        time.sleep(self.c._interval())
        return items, total, truncated, holders

    def ensure_basic(self, pid, level=0):
        """工商信息+股东兜底(basicAllDataAjax); 断点化.
        超过 basic_levels 的层不采集(直接返回None, 不落断点, 调参后重跑可补).
        失败不落断点(重跑会补), -> (basic|None, holders)"""
        if level > self.basic_levels:
            return None, []
        if self.s.has(f"basic:{pid}"):
            rec = self.s.get(f"basic:{pid}")
            holders = (self.s.get(f"holder:{pid}") or {}).get("items")
            if holders is None:
                holders = rec.get("holders") or []
            return rec.get("basic") or {}, holders
        basic, holders = self.c.basic(pid)
        if basic is None:
            log(f"  !! basic 获取失败(未落断点): {pid}")
            self._basic_fail += 1
            if self._basic_fail >= 5:
                log("!! 连续5家公司 basic 失败: 疑似长时间限流, 先行停止。\n"
                    "    已采数据已落盘, 等 10-30 分钟后重跑同命令自动续传")
                raise SystemExit(3)
            return None, []
        self._basic_fail = 0
        self.s.write({"key": f"basic:{pid}", "kind": "basic", "pid": pid,
                      "basic": basic, "holders": holders})
        if holders and not self.s.has(f"holder:{pid}"):
            self.s.write({"key": f"holder:{pid}", "kind": "holder", "pid": pid,
                          "items": holders, "src": "basic"})
        time.sleep(self.c._interval())
        return basic, holders

    def kept_children(self, pid, items):
        """达标子节点(按比例) -> [(child_pid, 名称, 比例)]"""
        out = []
        for cpid, cname, it in iter_companies(items):
            if not cpid or cpid == pid:
                continue
            ratio = parse_ratio(pick(it, RATIO_KEYS))
            ok_ratio = (ratio is None and self.keep_unknown) or \
                       (ratio is not None and ratio >= self.min_ratio)
            if ok_ratio:
                out.append((cpid, cname, ratio))
        return out

    # ---------------- 向下穿透 ----------------
    def run_down(self, names):
        log(f"向下穿透: depth={self.depth} min_ratio={self.min_ratio}% "
            f"排除状态={self.ex_status} 名单={len(names)}家")
        roots = []
        for name in names:
            comp = self.resolve(name)
            if not comp or not comp.get("pid"):
                log(f"  !! 未匹配: {name}")
                continue
            log(f"  根企业: {comp['entName']} (pid={comp['pid']})")
            roots.append((str(comp["pid"]), comp["entName"]))
        if not roots:
            log("无根企业可处理")
            return
        for pid, _ in roots:
            self.ensure_basic(pid)          # 根的工商信息

        frontier = deque([(pid, 0, name) for pid, name in roots])
        seen = {pid for pid, _ in roots}

        # 断点重放: 从已存 invest 记录恢复队列与basic缺口
        i = 0
        while i < len(frontier):
            pid, level, _ = frontier[i]
            i += 1
            rec = self.s.get(f"invest:{pid}")
            if rec is None:
                continue
            for cpid, _n, _r in self.kept_children(pid, rec.get("items")):
                basic, _bh = self.ensure_basic(cpid, level + 1)  # 补basic
                if basic is not None and excluded_by_status(
                        basic.get("openStatus"), self.ex_status):
                    continue
                if level + 1 < self.depth and cpid not in seen:
                    seen.add(cpid)
                    frontier.append((cpid, level + 1, _n))
        todo = sum(1 for pid, _l, _n in frontier
                   if not self.s.has(f"invest:{pid}"))
        log(f"断点重放完成: 待采股权图 {todo} 家")

        # 现场采集: 边采边扩
        idx = 0
        while idx < len(frontier):
            pid, level, name = frontier[idx]
            idx += 1
            if self.s.has(f"invest:{pid}"):
                continue
            if self.limit and self._expanded >= self.limit:
                log(f"已达 --limit {self.limit}, 停止展开")
                break
            label = "根" if level == 0 else f"L{level}"
            log(f"[{label}] 采集股权图: {name}")
            items, total, truncated, _h = self.fetch_stockchart(pid)
            if items is None:
                continue
            if truncated:
                log(f"  !! 单次上限截断: 采到{len(items)}/{total} (非VIP限制)")
            kept = self.kept_children(pid, items)
            drop = 0
            for cpid, cname, _r in kept:
                basic, _bh = self.ensure_basic(cpid, level + 1)
                if basic is not None and excluded_by_status(
                        basic.get("openStatus"), self.ex_status):
                    drop += 1
                    continue
                if level + 1 < self.depth and cpid not in seen:
                    seen.add(cpid)
                    frontier.append((cpid, level + 1, cname))
            log(f"  对外投资 {len(items)} 条(总{total}), 达标 {len(kept)} 条"
                + (f", 状态剔除 {drop}" if drop else "")
                + f", 队列剩余 {len(frontier) - idx}")

    # ---------------- 向上股权链 ----------------
    def run_up(self, names):
        max_depth = int(self.cfg.get("max_up_depth", 8))
        min_ratio_up = float(self.cfg.get("min_ratio_up", 10.0))
        log(f"向上股权链: max_depth={max_depth} min_ratio_up={min_ratio_up}%")
        for name in names:
            comp = self.resolve(name)
            if not comp or not comp.get("pid"):
                log(f"  !! 未匹配: {name}")
                continue
            pid = str(comp["pid"])
            if self.s.has(f"up:{pid}"):
                log(f"  [断点] 上溯已完成, 跳过: {comp['entName']}")
                continue
            log(f"  上溯: {comp['entName']} (pid={pid})")
            chains = []
            self._walk_up(pid, [comp["entName"]], chains, 0, max_depth,
                          min_ratio_up, {pid})
            self.s.write({"key": f"up:{pid}", "kind": "up", "q": name,
                          "hit": comp, "chains": chains})
            for ch in chains:
                log("    " + " → ".join(ch))

    def _holders_of(self, pid):
        rec = self.s.get(f"holder:{pid}")
        if rec is not None:
            return rec.get("items") or []
        _it, _t, _tr, holders = self.fetch_stockchart(pid)
        return holders

    def _walk_up(self, pid, path, chains, depth, max_depth, min_ratio_up, seen):
        if depth >= max_depth:
            chains.append(list(path) + ["…(达到最大层级)"])
            return
        holders = self._holders_of(pid)
        if not holders:
            chains.append(list(path) + ["(无股东数据)"])
            return
        corp, persons = [], []
        for hpid, hname, it in iter_companies(holders):
            ratio = parse_ratio(pick(it, RATIO_KEYS))
            if hpid:
                if ratio is not None and ratio >= min_ratio_up:
                    corp.append((hpid, hname, ratio))
            else:
                persons.append(hname)
        if not corp:
            chains.append(list(path) + (persons[:2] or ["(无法人股东)"]))
            return
        for hpid, hname, _r in corp[:3]:          # 每层最多追 3 个法人股东
            if hpid in seen:
                chains.append(list(path) + [f"{hname}(股权环)"])
                continue
            self._walk_up(hpid, path + [hname], chains, depth + 1,
                          max_depth, min_ratio_up, seen | {hpid})


# ================================================================ 主流程
def main():
    ap = argparse.ArgumentParser(description="爱企查股权穿透/子公司关系收集")
    ap.add_argument("company", nargs="?", help="单个单位名称(与 --batch 二选一)")
    ap.add_argument("--batch", help="单位名单文件(每行一个工商全称)")
    ap.add_argument("-m", "--mode", choices=["down", "up"], default="down")
    ap.add_argument("--depth", type=int, help="向下穿透层数(默认config)")
    ap.add_argument("--min-ratio", type=float, help="控股比例阈值%%(默认config)")
    ap.add_argument("--limit", type=int, help="最多现场展开公司数(调试)")
    ap.add_argument("--basic-levels", type=int,
                    help="basicAllDataAjax只采前N层(根=0), 大幅降请求量")
    ap.add_argument("--out", help="输出目录(默认config.out)")
    ap.add_argument("--headed", action="store_true", help="预热浏览器可见")
    ap.add_argument("--use-edge", action="store_true",
                    help="预热用本机 Edge 通道(过检测更稳)")
    ap.add_argument("--re-warm", action="store_true", help="丢弃旧令牌重新预热")
    args = ap.parse_args()

    cfg = load_config()
    for k, v in (("depth", args.depth), ("min_ratio", args.min_ratio),
                 ("limit", args.limit), ("basic_levels", args.basic_levels),
                 ("out", args.out)):
        if v is not None:
            cfg[k] = v
    if args.headed:
        cfg["headed"] = True
    if args.use_edge:
        cfg["use_edge"] = True

    if not (cfg.get("cookie") or "").strip():
        print("!! config.json 的 cookie 为空: 匿名访问会被百度安全验证拦截。\n"
              "   请用百度账号登录 https://aiqicha.baidu.com 后, F12->网络->"
              "任一 aiqicha.baidu.com 请求->复制整串 Cookie 填入 config.json。",
              file=sys.stderr)
        sys.exit(2)

    names = []
    if args.batch:
        p = Path(args.batch)
        if not p.is_absolute():
            p = ROOT / p
        names = [l.strip() for l in
                 p.read_text(encoding="utf-8").splitlines()
                 if l.strip() and not l.strip().startswith("#")]
    elif args.company:
        names = [args.company]
    else:
        ap.error("需提供单位名称或 --batch")

    out_dir = ROOT / cfg.get("out", "output")
    out_dir.mkdir(parents=True, exist_ok=True)
    if args.re_warm and (out_dir / "tokens.json").exists():
        (out_dir / "tokens.json").unlink()

    client = AiqichaClient(cfg, out_dir)
    store = Store(out_dir)
    engine = Engine(client, cfg, store)

    if args.mode == "up":
        engine.run_up(names)
    else:
        engine.run_down(names)

    log(f"采集完成. 数据: {store.path}")
    log(f"下一步出表: py make_excel.py --dir {out_dir.name}")


if __name__ == "__main__":
    main()
