# -*- coding: utf-8 -*-
"""dns_probe — ④C DNS解析探测: 通配检测 + 字典暴力(自学习前缀+证书名单) + HTTP存活验证

用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/dns_probe.py --src 某省级运营商 [--threads 20]

输入: 步骤③输出/{src}_步骤④种子域名.txt (仅域名根参与; IP/主机级种子跳过)
      步骤④输出/{src}_证书新主机.txt   (④B产出, 存在则并入候选)
      步骤④输出/{src}_Web资产URL.json  (自学习已有主机前缀 + 存活判定基准)
产物: 存活新主机直接并入 {src}_Web资产URL.json/.csv (ORG列标注"DNS探测发现")
      步骤④输出/{src}_dns发现.jsonl (解析明细), {src}_dns进度.json (断点)
依赖: py -m pip install dnspython
"""
import argparse
import concurrent.futures as cf
import csv
import http.client
import json
import os
import random
import string
import threading
from urllib.parse import urlparse

import dns.resolver

SUF2 = {"com.cn": 2, "net.cn": 2, "com.hk": 2, "org.cn": 2, "gov.cn": 2}
RESOLVERS = ["223.5.5.5", "119.29.29.29", "114.114.114.114"]
VALID_STATUS = {200, 201, 204, 206, 301, 302, 303, 307, 308, 400, 401, 403, 405, 500}
UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"


def root_of(h):
    h = (h or "").lower().strip(".")
    if not h or h.replace(".", "").isdigit():
        return ""
    p = h.split(".")
    n = SUF2.get(".".join(p[-2:]), 1)
    return ".".join(p[-(n + 1):])


def make_resolver():
    r = dns.resolver.Resolver(configure=False)
    r.nameservers = RESOLVERS[:]
    r.timeout = 4
    r.lifetime = 6
    return r


_tls = threading.local()


def resolve(host):
    """返回 (A记录IP列表, CNAME) 或 None(NXDOMAIN/失败)"""
    if not hasattr(_tls, "r"):
        _tls.r = make_resolver()
    try:
        ans = _tls.r.resolve(host, "A")
        ips = [a.address for a in ans if a.rdtype == 1]
        return ips or None, ""
    except dns.resolver.NoAnswer:
        return None, ""
    except dns.resolver.NXDOMAIN:
        return None, ""
    except dns.resolver.NoNameservers:
        # 可能是CNAME, 再查一次
        try:
            ans = _tls.r.resolve(host, "CNAME")
            cn = str(ans[0].target).rstrip(".")
            return None, cn
        except Exception:
            return None, ""
    except Exception:
        return None, ""


def http_alive(host):
    """HEAD/GET 探测, 返回 (url, status, title) 或 None"""
    for scheme in ("https", "http"):
        try:
            c = http.client.HTTPSConnection(host, timeout=6) if scheme == "https" \
                else http.client.HTTPConnection(host, timeout=6)
            c.request("GET", "/", headers={"User-Agent": UA, "Host": host})
            resp = c.getresponse()
            status = resp.status
            body = resp.read(4096) if status in VALID_STATUS else b""
            title = ""
            if body:
                s = body.decode("utf-8", "ignore")
                if "<title" in s.lower():
                    t = s.lower().split("<title")[1].split(">", 1)[1].split("</title")[0]
                    title = t.strip()[:60]
            c.close()
            if status in VALID_STATUS:
                url = f"{scheme}://{host}"
                return url, status, title
        except Exception:
            continue
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True)
    ap.add_argument("--seeds", default="")
    ap.add_argument("--dict", default=os.path.join(os.path.dirname(__file__), "子域字典.txt"))
    ap.add_argument("--threads", type=int, default=20)
    a = ap.parse_args()

    seeds_file = a.seeds or os.path.join("步骤③输出", f"{a.src}_步骤④种子域名.txt")
    seeds = [l.strip().lower() for l in open(seeds_file, encoding="utf-8") if l.strip()]
    # 边界保护: 只暴力"种子本身=可注册根域"的域; 主机级种子(如ln.10086.cn)的父根域
    # (10086.cn=集团全域)不属本项目范围, 严禁外推 (2026-10实测教训: 曾拉入16个集团资产)
    roots = sorted({s for s in seeds if root_of(s) == s})
    print(f"[④C] {a.src}: 暴力根域 {len(roots)} 个 (主机级种子的父根域已排除)")

    outdir = "步骤④输出"
    j4 = os.path.join(outdir, f"{a.src}_Web资产URL.json")
    rows4 = json.load(open(j4, encoding="utf-8")) if os.path.exists(j4) else []
    known_hosts = {(r.get("host") or "").lower() for r in rows4}
    seen_ipport = {f'{r.get("ip")}:{r.get("port")}' for r in rows4}

    # 候选名: 字典 ∪ 自学习前缀 ∪ 证书新主机
    words = [w.strip() for w in open(a.dict, encoding="utf-8") if w.strip()]
    learn = {h.split(".")[0] for h in known_hosts if h.count(".") >= 2}
    cert_new = []
    certf = os.path.join(outdir, f"{a.src}_证书新主机.txt")
    if os.path.exists(certf):
        cert_new = [l.strip() for l in open(certf, encoding="utf-8") if l.strip()]
    print(f"候选: 字典{len(words)} + 自学习前缀{len(learn)} + 证书新主机{len(cert_new)}")

    prog = os.path.join(outdir, f"{a.src}_dns进度.json")
    done_roots = set(json.load(open(prog, encoding="utf-8")).get("done", [])) if os.path.exists(prog) else set()
    detail = os.path.join(outdir, f"{a.src}_dns发现.jsonl")

    new_rows = []
    for root in roots:
        if root in done_roots:
            continue
        # 通配检测
        rnd = "".join(random.choices(string.ascii_lowercase + string.digits, k=12))
        wild_ips, _ = resolve(f"{rnd}.{root}")
        wildcard = bool(wild_ips)
        cands = [f"{w}.{root}" for w in words if f"{w}.{root}" not in known_hosts]
        cands += [c for c in cert_new if c.endswith("." + root) and c not in known_hosts]
        cands = sorted(set(cands))
        print(f"  [{root}] 通配={'是' if wildcard else '否'} 候选{len(cands)}", flush=True)

        resolved = []
        with cf.ThreadPoolExecutor(max_workers=a.threads) as ex:
            for host, res in zip(cands, ex.map(resolve, cands)):
                ips = res[0] if isinstance(res, tuple) else res
                if not ips:
                    continue
                if wildcard and set(ips) <= set(wild_ips or []):
                    continue  # 泛解析IP, 丢弃
                resolved.append((host, ips))
        # HTTP存活
        added = 0
        with open(detail, "a", encoding="utf-8") as df:
            with cf.ThreadPoolExecutor(max_workers=a.threads) as ex:
                for host, alive in zip([h for h, _ in resolved],
                                       ex.map(http_alive, [h for h, _ in resolved])):
                    ips = dict(resolved)[host]
                    df.write(json.dumps({"host": host, "ips": ips,
                                         "alive": bool(alive), "wildcard_zone": wildcard},
                                        ensure_ascii=False) + "\n")
                    if alive:
                        url, status, title = alive
                        ip = ips[0]
                        k = f"{ip}:{443 if url.startswith('https') else 80}"
                        if k in seen_ipport:
                            continue
                        seen_ipport.add(k)
                        row = {"url": url, "host": host, "ip": ip,
                               "port": 443 if url.startswith("https") else 80,
                               "status": status, "title": title, "service": "https" if url.startswith("https") else "http",
                               "org": "DNS探测发现", "asn": "", "city": "", "icp": ""}
                        rows4.append(row)
                        new_rows.append(row)
                        added += 1
                        print(f"    + {url} [{status}] {title[:24]}", flush=True)
        done_roots.add(root)
        json.dump({"done": sorted(done_roots)}, open(prog, "w", encoding="utf-8"))
        print(f"  [{root}] 解析成功{len(resolved)} 存活并入{added}", flush=True)

    json.dump(rows4, open(j4, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    with open(os.path.join(outdir, f"{a.src}_Web资产URL.csv"), "w", encoding="utf-8-sig", newline="") as f:
        w = csv.writer(f)
        w.writerow(["URL", "主机名", "IP", "端口", "状态码", "标题", "服务", "所属单位(ORG)", "城市", "ICP备案号"])
        for r in rows4:
            w.writerow([r["url"], r["host"], r["ip"], r["port"], r["status"],
                        r["title"], r["service"], r["org"], r["city"], r["icp"]])
    print(f"[完成] 总资产{len(rows4)} (本次+{len(new_rows)})")


if __name__ == "__main__":
    main()
