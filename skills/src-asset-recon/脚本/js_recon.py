# -*- coding: utf-8 -*-
"""js_recon — ④E JS信息通道: JSFinder批量提取JS里的URL/子域名 + 根域白名单归属反查 + 存活入池

用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/js_recon.py --src 某项目授权目标 [--max-hosts 150] [--batch 20]

流程(模式二·增强档):
  1) 读 ④A/B/C/D 产出的 {src}_Web资产URL.json, 按主机去重(每主机取1-2条入口URL)
  2) 分批调 JSFinder.py -f 批文件 -ou 原始URL清单 (逐页抓JS并提取, 单线程天然低频)
  3) 归属反查: 新主机名的注册根域 ∈ 种子根域白名单 → 属于目标; 否则剔除(观察计数)
  4) 新主机 DNS+HTTP 存活验证 → 存活并入 {src}_Web资产URL.json (ORG列=JS提取发现)
  5) 已知主机下的新路径(接口/后台路径) 存 {src}_js接口路径.txt 供测试参考
断点: {src}_js进度.json (已处理主机); 原始行: {src}_js发现.jsonl
"""
import argparse
import json
import os
import re
import subprocess
import sys
import time
from urllib.parse import urlparse

import requests

SUF2 = {"com.cn": 2, "net.cn": 2, "com.hk": 2, "org.cn": 2, "gov.cn": 2}
VALID_STATUS = {200, 201, 204, 206, 301, 302, 303, 307, 308, 400, 401, 403, 405, 500}
UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"
# 内容安全护栏: 标题含赌博/色情等spam词的不入资产池, 转可疑内容研判
# (实测教训: 某省级运营商eisaas.cn裸域被停放色情站, 属疑似劫持而非在册资产)
SPAM_WORDS = ("激情", "床戏", "成 人", "裸聊", "彩票", "博彩", "赌场", "澳门赌", "贷款秒批", " AV")


def root_of(h):
    h = (h or "").lower().strip(".")
    if not h or h.replace(".", "").isdigit() or h.count(".") < 1:
        return ""
    p = h.split(".")
    n = SUF2.get(".".join(p[-2:]), 1)
    return ".".join(p[-(n + 1):]) if len(p) > n else ""


def dns_alive(host):
    try:
        import dns.resolver
        r = dns.resolver.Resolver(configure=False)
        r.nameservers = ["223.5.5.5", "119.29.29.29"]
        r.timeout, r.lifetime = 3, 5
        ans = r.resolve(host, "A")
        return [a.address for a in ans if a.rdtype == 1] or None
    except Exception:
        return None


def http_alive(host, ips):
    """HTTPSConnection按域名连(SNI)直连解析IP"""
    for scheme, port in (("https", 443), ("http", 80)):
        try:
            import socket
            import ssl
            if scheme == "https":
                ctx = ssl.create_default_context()
                ctx.check_hostname = False
                ctx.verify_mode = ssl.CERT_NONE
                s = socket.create_connection((ips[0], port), timeout=6)
                ss = ctx.wrap_socket(s, server_hostname=host)
                ss.sendall(f"GET / HTTP/1.1\r\nHost: {host}\r\nUser-Agent: {UA}\r\nConnection: close\r\n\r\n".encode())
                data = b""
                while len(data) < 4096:
                    chunk = ss.recv(2048)
                    if not chunk:
                        break
                    data += chunk
                ss.close()
            else:
                s = socket.create_connection((ips[0], port), timeout=6)
                s.sendall(f"GET / HTTP/1.1\r\nHost: {host}\r\nUser-Agent: {UA}\r\nConnection: close\r\n\r\n".encode())
                data = b""
                while len(data) < 4096:
                    chunk = s.recv(2048)
                    if not chunk:
                        break
                    data += chunk
                s.close()
            m = re.match(rb"HTTP/\S+\s+(\d+)", data)
            status = int(m.group(1)) if m else 0
            title = ""
            if b"<title" in data.lower():
                t = data.lower().split(b"<title")[1].split(b">", 1)[1].split(b"</title")[0]
                title = t.decode("utf-8", "ignore").strip()[:60]
            if status in VALID_STATUS:
                return f"{scheme}://{host}", status, title, port
        except Exception:
            continue
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True)
    ap.add_argument("--max-hosts", type=int, default=150, help="最多处理主机数(入口URL采样)")
    ap.add_argument("--batch", type=int, default=20, help="JSFinder每批URL数(批间休眠)")
    a = ap.parse_args()

    here = os.path.dirname(os.path.abspath(__file__))
    jsf = os.path.join(here, "JSFinder.py")
    outdir = "步骤④输出"
    j4 = os.path.join(outdir, f"{a.src}_Web资产URL.json")
    rows = json.load(open(j4, encoding="utf-8"))
    known_hosts = {(r.get("host") or "").lower() for r in rows}
    seen_ipport = {f'{r.get("ip")}:{r.get("port")}' for r in rows}

    seeds = [l.strip().lower() for l in open(os.path.join("步骤③输出", f"{a.src}_步骤④种子域名.txt"), encoding="utf-8") if l.strip()]
    roots = {root_of(s) for s in seeds} - {""}

    # 每主机取1条最短路径的入口URL
    by_host = {}
    for r in rows:
        h = (r.get("host") or "").lower()
        u = r.get("url") or ""
        if h and u:
            score = len(urlparse(u).path)
            if h not in by_host or score < by_host[h][1]:
                by_host[h] = (u, score)
    entries = sorted(by_host.values(), key=lambda x: x[1])
    entries = [u for u, _ in entries][:a.max_hosts]
    print(f"[④E] {a.src}: ④资产{len(rows)}条 → 主机{len(by_host)} → 入口采样{len(entries)}条")

    prog = os.path.join(outdir, f"{a.src}_js进度.json")
    done = set(json.load(open(prog, encoding="utf-8")).get("done", [])) if os.path.exists(prog) else set()
    raw_out = os.path.join(outdir, f"{a.src}_js发现.jsonl")
    found_urls = set()
    if os.path.exists(raw_out):
        for l in open(raw_out, encoding="utf-8"):
            if l.strip():
                found_urls.add(json.loads(l).get("url", ""))
    new_raw = []

    # 分批跑JSFinder(绝对路径传参, 避免cwd歧义)
    todo = [u for u in entries if u not in done]
    tmp_in = os.path.abspath(os.path.join(outdir, f"{a.src}_js_in.txt"))
    tmp_ou = os.path.abspath(os.path.join(outdir, f"{a.src}_js_out.txt"))
    for i in range(0, len(todo), a.batch):
        chunk = todo[i:i + a.batch]
        open(tmp_in, "w", encoding="utf-8").write("\n".join(chunk) + "\n")
        if os.path.exists(tmp_ou):
            os.remove(tmp_ou)
        r = subprocess.run([sys.executable, "-X", "utf8", jsf, "-f", tmp_in, "-ou", tmp_ou],
                           capture_output=True, text=True, encoding="utf-8", errors="replace")
        if os.path.exists(tmp_ou):
            for u in open(tmp_ou, encoding="utf-8"):
                u = u.strip()
                if u and u not in found_urls:
                    found_urls.add(u)
                    new_raw.append(u)
        for u in chunk:
            done.add(u)
        json.dump({"done": sorted(done)}, open(prog, "w", encoding="utf-8"))
        with open(raw_out, "a", encoding="utf-8") as rf:
            for u in new_raw:
                rf.write(json.dumps({"url": u}, ensure_ascii=False) + "\n")
        print(f"  批{i // a.batch + 1}: {len(chunk)}入口 → 累计URL {len(found_urls)} (本批新增{len(new_raw)})", flush=True)
        new_raw = []
        time.sleep(5)

    # ── 归属反查 + 分类 ──
    new_hosts, new_paths, out_scope = [], [], 0
    for u in found_urls:
        try:
            h = (urlparse(u).netloc or "").lower().split(":")[0]
        except Exception:
            continue
        if not h:
            continue
        if root_of(h) not in roots:
            out_scope += 1
            continue
        if h not in known_hosts:
            new_hosts.append(h)
        else:
            p = urlparse(u).path
            if p and p != "/":
                new_paths.append(u)
    new_hosts = sorted(set(new_hosts))
    new_paths = sorted(set(new_paths))
    print(f"[归属反查] URL总数{len(found_urls)} | 种子外剔除{out_scope} | 新主机{len(new_hosts)} | 新路径{len(new_paths)}")

    # 新主机存活验证并入④(spam内容护栏: 转可疑研判清单, 不入池)
    added = 0
    suspicious = []
    for h in new_hosts:
        ips = dns_alive(h)
        if not ips:
            continue
        alive = http_alive(h, ips)
        if not alive:
            continue
        url, status, title, port = alive
        if any(w in title for w in SPAM_WORDS):
            suspicious.append(f"[可疑内容/疑似劫持] {url} ip={ips[0]} 标题={title}")
            continue
        k = f"{ips[0]}:{port}"
        if k in seen_ipport:
            continue
        seen_ipport.add(k)
        rows.append({"url": url, "host": h, "ip": ips[0], "port": port,
                     "status": status, "title": title, "service": "https" if port == 443 else "http",
                     "org": "JS提取发现", "asn": "", "city": "", "icp": ""})
        added += 1
        print(f"    + {url} [{status}] {title[:24]}", flush=True)
    if suspicious:
        with open(os.path.join(outdir, f"{a.src}_可疑内容研判.txt"), "a", encoding="utf-8") as f:
            f.write("\n".join(suspicious) + "\n")
        print(f"[护栏] {len(suspicious)}条spam内容拦下入研判清单")

    json.dump(rows, open(j4, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    with open(os.path.join(outdir, f"{a.src}_Web资产URL.csv"), "w", encoding="utf-8-sig", newline="") as f:
        import csv
        w = csv.writer(f)
        w.writerow(["URL", "主机名", "IP", "端口", "状态码", "标题", "服务", "所属单位(ORG)", "城市", "ICP备案号"])
        for r in rows:
            w.writerow([r["url"], r["host"], r["ip"], r["port"], r["status"],
                        r["title"], r["service"], r["org"], r["city"], r["icp"]])
    with open(os.path.join(outdir, f"{a.src}_js接口路径.txt"), "w", encoding="utf-8") as f:
        f.write("\n".join(new_paths) + "\n")
    print(f"[完成] 总资产{len(rows)} (+{added}) | 接口路径{len(new_paths)} -> {a.src}_js接口路径.txt")


if __name__ == "__main__":
    main()
