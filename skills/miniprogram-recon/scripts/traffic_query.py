#!/usr/bin/env python3
"""Query the Woodpecker traffic store (MITM recorded + imported HAR) from the shell.

Usage:
  python3 traffic_query.py --data <woodpecker data dir> [filters] [--show ID]

Filters:
  --host SUBSTR     host contains
  --url SUBSTR      url contains
  --method GET      exact method
  --status 2xx|4xx|200
  --q TEXT          url/url_template contains
  --limit N         default 50 (max 500)
  --show ID         print the stored request.http + response.http for one exchange id
"""

from __future__ import annotations

import argparse
import os
import sqlite3
import sys
from datetime import datetime
from pathlib import Path


def open_db(data_dir: str):
    db = Path(data_dir) / "traffic" / "_index" / "index.sqlite"
    if not db.exists():
        print(f"流量索引不存在：{db}\n（确认 --data 指向 Woodpecker 数据目录，或先录制/导入流量）", file=sys.stderr)
        sys.exit(1)
    uri = db.resolve().as_uri() + "?mode=ro"
    return sqlite3.connect(uri, uri=True), Path(data_dir) / "traffic"


def main() -> int:
    ap = argparse.ArgumentParser(description="Query Woodpecker traffic store")
    ap.add_argument("--data", default=os.environ.get("WOODPECKER_DATA_DIR", ""), help="Woodpecker data 目录")
    ap.add_argument("--host", default="")
    ap.add_argument("--url", default="")
    ap.add_argument("--method", default="")
    ap.add_argument("--status", default="", help="2xx/3xx/4xx/5xx 或精确状态码")
    ap.add_argument("--q", default="", help="url 关键词")
    ap.add_argument("--limit", type=int, default=50)
    ap.add_argument("--show", default="", help="打印某条 exchange 的请求/响应全文")
    args = ap.parse_args()
    if not args.data:
        print("缺少 --data（Woodpecker 数据目录）", file=sys.stderr)
        return 1
    con, traffic_root = open_db(args.data)

    if args.show:
        row = con.execute("SELECT path,id,host,method,url,status FROM exchanges WHERE id=?", (args.show,)).fetchone()
        if not row:
            print(f"未找到 exchange: {args.show}", file=sys.stderr)
            return 1
        rel, eid, host, method, url, status = row
        base = traffic_root / rel
        print(f"# {eid}  {method} {status}  {url}\n# dir: {base}")
        for fn in ("request.http", "response.http"):
            p = base / fn
            print(f"\n===== {fn} =====")
            print(p.read_text(encoding="utf-8", errors="replace") if p.exists() else "(missing)")
        return 0

    where = []
    params: list = []
    if args.host:
        where.append("host LIKE ?")
        params.append(f"%{args.host}%")
    if args.url:
        where.append("url LIKE ?")
        params.append(f"%{args.url}%")
    if args.q:
        where.append("(url LIKE ? OR url_template LIKE ?)")
        params.extend([f"%{args.q}%", f"%{args.q}%"])
    if args.method:
        where.append("method = ?")
        params.append(args.method.upper())
    if args.status:
        s = args.status.lower()
        if s in ("2xx", "3xx", "4xx", "5xx"):
            lo, hi = int(s[0]) * 100, int(s[0]) * 100 + 99
            where.append("status BETWEEN ? AND ?")
            params.extend([lo, hi])
        elif s.isdigit():
            where.append("status = ?")
            params.append(int(s))
    sql = "SELECT id,ts,method,status,host,url,resp_len FROM exchanges"
    if where:
        sql += " WHERE " + " AND ".join(where)
    sql += " ORDER BY ts DESC LIMIT ?"
    params.append(max(1, min(args.limit, 500)))
    rows = con.execute(sql, params).fetchall()
    if not rows:
        print("(无匹配流量)")
        return 0
    print(f"{'id':<24} {'time':<19} {'method':<7} {'status':<6} {'len':>8}  url")
    for eid, ts, method, status, host, url, rlen in rows:
        t = datetime.fromtimestamp(ts).strftime("%Y-%m-%d %H:%M:%S") if ts else "-"
        print(f"{eid:<24} {t:<19} {str(method):<7} {str(status):<6} {str(rlen):>8}  {url}")
    print(f"\n共 {len(rows)} 条（--limit 控制，最多 500）。查看报文: --show <id>")
    return 0


if __name__ == "__main__":
    sys.exit(main())
