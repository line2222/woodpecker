# -*- coding: utf-8 -*-
"""cert_recon — ④B 证书反查(FOFA版): 用 cert="根域" 语法从测绘库证书SAN挖未公示子域

由 Quake 版移植(2026-11, Quake→FOFA):
  - 认证: fofa_key.txt(工作区根目录, 一行 `邮箱:Key`) 或环境变量 FOFA_EMAIL/FOFA_KEY
  - 查询: cert="根域" (匹配证书域名/CN/SAN 含该串——子串匹配, 客户端按根域后缀过滤)
  - 字段: cert.domain 直接返回证书域名列表 + cert.subject.cn, 无需解析PEM
  - 限频: [45012]/HTTP429 "请求速度过快" → 自动退避 6s×n; 网络异常亦退避

用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/cert_recon.py --src 某省级运营商

输入: 步骤③输出/{src}_步骤④种子域名.txt (只用可注册根域, IP/主机级种子跳过)
      fofa_key.txt (工作区根目录)
产物: 步骤④输出/{src}_证书新主机.txt   <- ④A未出现的子域名单(喂给dns_probe解析)
      步骤④输出/{src}_证书原始行.jsonl (根域|名称)
      步骤④输出/{src}_cert进度.json    (断点: 重跑只补未查根域; 汇总读全部原始行)
成本: 按返回行扣F点/额度, 每根域上限100行(可 --size 调)
说明: 不依赖crt.sh/境外网络; 通配符证书(*.域)单独标注=DNS暴力价值高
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
FIELDS = 'host,domain,ip,port,cert.domain,cert.subject.cn'
NAME_RE = re.compile(r'[A-Za-z0-9_*-]+(?:\.[A-Za-z0-9_-]+)+')
SUF2 = {"com.cn": 2, "net.cn": 2, "com.hk": 2, "org.cn": 2, "gov.cn": 2}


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


def fofa_cert(root, size):
    """cert="根域" 检索, 限频/网络错误自动退避(最多4次)"""
    qb = base64.urlsafe_b64encode(f'cert="{root}"'.encode()).decode()
    r = None
    for i in range(4):
        r = api_get('/search/all', {'email': EMAIL, 'key': KEY, 'qbase64': qb,
                                    'size': size, 'fields': FIELDS, 'full': 'false'})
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


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True)
    ap.add_argument("--seeds", default="")
    ap.add_argument("--size", type=int, default=100, help="每根域返回行上限")
    a = ap.parse_args()

    seeds_file = a.seeds or os.path.join("步骤③输出", f"{a.src}_步骤④种子域名.txt")
    seeds = [l.strip().lower() for l in open(seeds_file, encoding="utf-8") if l.strip()]
    roots = {root_of(s) for s in seeds} - {""}
    todo = sorted({s for s in seeds if s in roots})
    print(f"[④B] {a.src}: 注册根域 {len(todo)} 个 <- 种子{len(seeds)}")

    outdir = "步骤④输出"
    os.makedirs(outdir, exist_ok=True)
    prog = os.path.join(outdir, f"{a.src}_cert进度.json")
    done = set(json.load(open(prog, encoding="utf-8")).get("done", [])) if os.path.exists(prog) else set()
    raw = os.path.join(outdir, f"{a.src}_证书原始行.jsonl")

    wildcard_roots = []
    spend = 0
    with open(raw, "a", encoding="utf-8") as rf:
        for root in todo:
            if root in done:
                continue
            r = fofa_cert(root, a.size)
            if r.get("error"):
                print(f"  [{root}] ERR {str(r.get('errmsg'))[:60]} ✗失败跳过(重跑续传)", flush=True)
                continue
            data = r.get("results") or []
            spend += len(data)
            names, has_wild = set(), False
            for it in data:
                host = strip_host(it[0] if len(it) > 0 else "")
                dom = str(it[1] if len(it) > 1 else "").strip().lower()
                # cert.domain(证书域名列表) + cert.subject.cn(CN), 正则抽域名形态的记号
                cert_str = ' '.join(str(x) for x in it[4:] if x is not None)
                cands = [n.lower() for n in NAME_RE.findall(cert_str)] + [host, dom]
                if any(n.startswith("*.") for n in cands):
                    has_wild = True
                for nm in cands:
                    nm = nm.strip().lstrip("*.").rstrip(".")
                    if nm == root or nm.endswith("." + root):
                        names.add(nm)
            if has_wild:
                wildcard_roots.append(root)
            for nm in sorted(names):
                rf.write(json.dumps({"根域": root, "名称": nm}, ensure_ascii=False) + "\n")
            done.add(root)
            json.dump({"done": sorted(done)}, open(prog, "w", encoding="utf-8"))
            print(f"  [{root}] ✓ {len(names)}名称 (行{len(data)}, 累计消耗~{spend})", flush=True)
            time.sleep(1.2)

    # 汇总: 读全部原始行(含历史轮次), 与④A主机比对
    all_names = set()
    if os.path.exists(raw):
        for l in open(raw, encoding="utf-8"):
            if l.strip():
                all_names.add(json.loads(l)["名称"])
    j4 = os.path.join(outdir, f"{a.src}_Web资产URL.json")
    known = set()
    if os.path.exists(j4):
        known = {(r.get("host") or "").lower() for r in json.load(open(j4, encoding="utf-8"))}
    new = sorted(n for n in all_names if n not in known and n not in roots)
    with open(os.path.join(outdir, f"{a.src}_证书新主机.txt"), "w", encoding="utf-8") as f:
        f.write("\n".join(new) + "\n")
    print(f"[完成] 证书名称{len(all_names)} | ④A已有{len(all_names) - len(new)} | 新发现{len(new)} | 消耗~{spend}")
    if wildcard_roots:
        print("[通配符证书域](DNS暴力价值高):", ", ".join(sorted(set(wildcard_roots))))
    if new:
        print("样例:", new[:10])


if __name__ == "__main__":
    main()
