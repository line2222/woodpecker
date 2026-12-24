# -*- coding: utf-8 -*-
"""hist_recon — ④D 历史站点探测(FOFA full=true 版): 泛解析预检跳过 + 噪音早停 + 新名字收益率早停

由 Quake 版移植(2026-11, Quake→FOFA):
  - 认证: fofa_key.txt(工作区根目录, 一行 `邮箱:Key`) 或环境变量 FOFA_EMAIL/FOFA_KEY
  - "历史"语义: FOFA 默认(full=false)只检索近一年数据, full=true 检索一年以上全量存量
    (对应 Quake latest:false); FOFA 无时间序列字段权限时 last_time 留空, 复活检测不受影响
  - 限频: [45012]/HTTP429 "请求速度过快" → 自动退避 6s×n

用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/hist_recon.py --src 某省级运营商 [--cap 150] [--keep-wildcard]

成本设计(2026-10实测教训, 原版一轮烧1.7万积分后重写):
  1. 泛解析预检(免费DNS): 随机子域能解析=该域是租户/容器域(如91ctf.com/eisaas.cn),
     历史里全是随机前缀子域 → 默认整个跳过(--keep-wildcard可改为仅采样50行)
  2. 随机前缀噪音早停: 一页新主机名中≥60%是乱码标签(hex/数字混合) → 停止翻页
  3. 新名字收益率早停: 连续两页新主机名<15% → 停止翻页(已学不到新东西)
  4. 默认cap=150/根域(原300), 价值在前100行(FOFA按更新时间排序=最近的名字)
  复活检测同步过滤PTR样主机(adsl/hwclouds等)与随机前缀, 减少人工甄别量
产物: 步骤④输出/{src}_历史资产.jsonl (主机名|末次出现|是否仍解析|是否已在④A)
"""
import argparse
import base64
import json
import os
import re
import time
from urllib.error import HTTPError
from urllib.parse import quote
from urllib.request import Request, urlopen

API = 'https://fofa.info/api/v1'
FIELDS = 'host,domain,ip,port,protocol,title'
SUF2 = {"com.cn": 2, "net.cn": 2, "com.hk": 2, "org.cn": 2, "gov.cn": 2}
PTR_WORDS = ("adsl", "hwclouds", "dial", "broad", "dynamic.163data", "googleusercontent",
             "compute", "amazonaws", "cloudfront", ".cname.")
# SaaS产品域: 历史里的主机名多为客户CNAME接入记录(非厂商自身资产), 默认跳过历史通道
SAAS_ROOTS = {"saaswaf.com", "secvendor-waf.cn", "websaas.cn", "websaas.com.cn", "saasddos.com",
              "dasddos.com", "secvendor-saas.com"}
RANDOM_RE = re.compile(r"^[0-9a-f]{6,}$|^[0-9a-z]*[0-9][0-9a-z]{4,}$")


def load_key():
    if os.path.exists('fofa_key.txt'):
        parts = [p for p in open('fofa_key.txt', encoding='utf-8').read().split() if p]
        if len(parts) == 1 and ':' in parts[0]:
            e, k = parts[0].split(':', 1)
            return e.strip(), k.strip()
        if len(parts) >= 2:
            return parts[0].strip(), parts[1].strip()
        raise SystemExit('[凭证] fofa_key.txt 格式应为: 一行 `邮箱:Key`')
    e, k = os.environ.get('FOFA_EMAIL', '').strip(), os.environ.get('FOFA_KEY', '').strip()
    if e and k:
        return e, k
    raise SystemExit('[凭证] 缺 fofa_key.txt(工作区根目录, 一行 `邮箱:Key`) 或环境变量 FOFA_EMAIL/FOFA_KEY')


EMAIL, KEY = load_key()


def api_get(path, params):
    qs = '&'.join(f'{k}={quote(str(v), safe="")}' for k, v in params.items())
    req = Request(f'{API}{path}?{qs}', method='GET')
    try:
        with urlopen(req, timeout=40) as r:
            return json.loads(r.read().decode())
    except HTTPError as e:
        try:
            return json.loads(e.read().decode())
        except Exception:
            return {'error': True, 'errmsg': f'HTTP {e.code}'}
    except Exception as e:
        return {'error': True, 'errmsg': f'network: {type(e).__name__}'}


def search(q, size, start):
    """FOFA检索(full=true 含一年以上数据); start为行偏移, page=start//size+1; 限频自动退避"""
    qb = base64.urlsafe_b64encode(q.encode()).decode()
    r = None
    for i in range(4):
        r = api_get('/search/all', {'email': EMAIL, 'key': KEY, 'qbase64': qb,
                                    'size': size, 'page': start // size + 1,
                                    'full': 'true', 'fields': FIELDS})
        if not r.get('error'):
            return r
        msg = str(r.get('errmsg') or '')
        if '45012' in msg or '429' in msg or '过快' in msg or msg.startswith('network'):
            time.sleep(6 * (i + 1))
            continue
        return r
    return r


def strip_host(h):
    h = str(h or '').strip().lower()
    for p in ('https://', 'http://'):
        if h.startswith(p):
            h = h[len(p):]
    return h.split('/')[0].split(':')[0]


def root_of(u):
    h = (u or "").lower().strip(".")
    if not h or h.replace(".", "").isdigit() or h.count(".") < 1:
        return ""
    p = h.split(".")
    n = SUF2.get(".".join(p[-2:]), 1)
    return ".".join(p[-(n + 1):]) if len(p) > n else ""


def is_random_label(host):
    """首标签是否像随机容器/租户名"""
    label = host.split(".")[0]
    return bool(RANDOM_RE.match(label)) or label.isdigit()


def is_ptr_like(host):
    h = host.lower()
    return any(w in h for w in PTR_WORDS)


def dns_resolve(host):
    try:
        import dns.resolver
        r = dns.resolver.Resolver(configure=False)
        r.nameservers = ["223.5.5.5", "119.29.29.29"]
        r.timeout, r.lifetime = 3, 5
        ans = r.resolve(host, "A")
        return [a.address for a in ans if a.rdtype == 1] or None
    except Exception:
        return None


def wildcard_check(root):
    """随机子域能否解析 → 泛解析判定"""
    import random, string
    rnd = "".join(random.choices(string.ascii_lowercase + string.digits, k=12))
    return bool(dns_resolve(f"{rnd}.{root}"))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True)
    ap.add_argument("--seeds", default="")
    ap.add_argument("--cap", type=int, default=150, help="每根域历史行上限")
    ap.add_argument("--keep-wildcard", action="store_true", help="泛解析域也采样(默认跳过)")
    ap.add_argument("--revive-check", type=int, default=50, help="复活检测主机数上限")
    a = ap.parse_args()

    seeds_file = a.seeds or os.path.join("步骤③输出", f"{a.src}_步骤④种子域名.txt")
    seeds = [l.strip().lower() for l in open(seeds_file, encoding="utf-8") if l.strip()]
    # 边界保护: 只查"种子本身=可注册根域"; 主机级种子的父根域不外推
    roots = sorted({s for s in seeds if root_of(s) == s})
    print(f"[④D] {a.src}: 历史根域 {len(roots)} 个 (cap={a.cap}, 泛解析域默认跳过, full=true全量档)")

    outdir = "步骤④输出"
    os.makedirs(outdir, exist_ok=True)
    prog = os.path.join(outdir, f"{a.src}_hist进度.json")
    done = set(json.load(open(prog, encoding="utf-8")).get("done", [])) if os.path.exists(prog) else set()
    out = os.path.join(outdir, f"{a.src}_历史资产.jsonl")

    j4 = os.path.join(outdir, f"{a.src}_Web资产URL.json")
    known = set()
    if os.path.exists(j4):
        known = {(r.get("host") or "").lower() for r in json.load(open(j4, encoding="utf-8"))}

    hist, skipped_wild, noisy_roots = {}, [], []
    spend = 0
    for root in roots:
        if root in done:
            continue
        # ── 0) SaaS产品域跳过: 历史主机名多为客户CNAME记录, 非厂商资产 ──
        if root in SAAS_ROOTS:
            print(f"  [{root}] SaaS产品域→跳过历史(客户CNAME记录, 非自身资产)", flush=True)
            skipped_wild.append(root + "(SaaS)")
            done.add(root)
            json.dump({"done": sorted(done)}, open(prog, "w", encoding="utf-8"))
            continue
        # ── 1) 泛解析预检(免费) ──
        if wildcard_check(root):
            if not a.keep_wildcard:
                print(f"  [{root}] 泛解析域→跳过历史(租户/容器域, 省额度)", flush=True)
                skipped_wild.append(root)
                done.add(root)
                json.dump({"done": sorted(done)}, open(prog, "w", encoding="utf-8"))
                continue
            cap = min(a.cap, 50)
        else:
            cap = a.cap
        q = f'domain="{root}"'   # ★不加 protocol= 条件(与 domain= 组合几乎不交集, 见提示词④经验表)
        start, root_hosts, low_yield = 0, {}, 0
        stop_reason = ""
        while start < cap:
            data = None
            r = search(q, 100, start)
            if r.get("error"):
                print(f"  [{root}] ERR {str(r.get('errmsg'))[:60]}", flush=True)
            else:
                data = r.get("results") or []
                spend += len(data)
            if data is None:
                stop_reason = "错误"
                break
            new_names = 0
            random_names = 0
            for it in data:
                host = strip_host(it[0] if len(it) > 0 else "")
                dom = str(it[1] if len(it) > 1 else "").strip().lower()
                ip = str(it[2] if len(it) > 2 else "")
                proto = str(it[4] if len(it) > 4 else "").lower()
                title = str(it[5] if len(it) > 5 else "")[:60]
                if proto not in ("http", "https"):   # 客户端 web 过滤
                    continue
                h = (host or dom or ip or "").lower()   # FOFA: host=完整主机名, domain=根域(所有行相同) → host 优先
                if not h or is_ptr_like(h):
                    continue
                if h not in root_hosts:
                    new_names += 1
                    if is_random_label(h):
                        random_names += 1
                # FOFA无lastupdatetime权限时留空; 按更新时间排序取到的已是较新记录
                root_hosts.setdefault(h, {"ip": ip, "last_time": "", "title": title})
            # ── 2) 噪音早停 ──
            if new_names >= 5 and random_names / max(new_names, 1) >= 0.6:
                stop_reason = f"噪音早停(随机前缀{random_names}/{new_names})"
                noisy_roots.append(root)
                break
            # ── 3) 收益率早停 ──
            if data and new_names < len(data) * 0.15:
                low_yield += 1
                if low_yield >= 2:
                    stop_reason = "收益率早停(连续两页无新名字)"
                    break
            else:
                low_yield = 0
            start += 100
            if len(data) < 100:
                break
            time.sleep(3)
        hist.update(root_hosts)
        done.add(root)
        json.dump({"done": sorted(done)}, open(prog, "w", encoding="utf-8"))
        print(f"  [{root}] 主机{len(root_hosts)} ({stop_reason or '完整'}) 累计消耗~{spend}", flush=True)
        time.sleep(3)

    # ── diff + 复活检测(过滤PTR/随机前缀) ──
    only_hist = sorted(h for h in hist if h not in known and not is_ptr_like(h) and not is_random_label(h))
    print(f"[泛解析跳过] {len(skipped_wild)}个: {', '.join(skipped_wild[:10])}")
    print(f"[diff] 历史主机{len(hist)} | ④A已有{len(hist) - len(only_hist)} | 疑似下线/改名{len(only_hist)}")
    revived = []
    for i, h in enumerate(only_hist[:a.revive_check]):
        if i and i % 10 == 0:
            time.sleep(1)
        ips = dns_resolve(h)
        if ips:
            revived.append((h, ips))
    with open(out, "w", encoding="utf-8") as of:
        for h, rec in sorted(hist.items()):
            rec2 = dict(rec)
            rec2["主机名"] = h
            rec2["在④A"] = h in known
            rec2["仍解析"] = any(h == rh for rh, _ in revived)
            of.write(json.dumps(rec2, ensure_ascii=False) + "\n")
    print(f"[复活] {len(revived)}个仍解析(候选转正, 人工复核):")
    for h, ips in revived[:20]:
        print("   ", h, ips[:2])
    print(f"[完成] 明细 -> {out} | 消耗~{spend}")


if __name__ == "__main__":
    main()
