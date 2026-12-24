# -*- coding: utf-8 -*-
"""生成股权穿透 Excel 报表(4 子表): 子公司明细 / 集团汇总 / 向上股权链 / 未匹配失败

- 独立使用: py make_excel.py [--dir output] [--min-ratio 50] [--depth 3]
- 从 collect.jsonl 重建股权图: 只调阈值/层数可直接重出表, 无需重爬
  (层数只能小于等于已爬深度, 调大需重爬)
"""
import argparse
import json
import re
import sys
from collections import defaultdict, deque
from datetime import datetime
from pathlib import Path

from openpyxl import Workbook
from openpyxl.styles import Alignment, Font, PatternFill
from openpyxl.utils import get_column_letter
from openpyxl.worksheet.properties import PageSetupProperties

sys.stdout.reconfigure(encoding="utf-8", errors="replace")

BASE = Path(__file__).parent
PRIMARY, GRAY = "1B2A4A", "F7F7F5"

NAME_KEYS = ("entName", "entname", "name", "companyName")
PID_KEYS = ("pid", "entId", "id", "companyId")
RATIO_KEYS = ("regRate", "subRate", "investRate", "ratio", "subscribedRatio")
CAP_KEYS = ("regCapital", "regCap", "capital")
STATUS_KEYS = ("openStatus", "status", "entStatus")
PERSON_KEYS = ("legalPerson", "legalPersonName", "personName")
HOLDER_NAME_KEYS = ("name", "personName", "shareholderName", "holderName",
                    "entName")
HOLDER_PID_KEYS = ("pid", "entId")


def pick(d, keys, default=None):
    if not isinstance(d, dict):
        return default
    low = {str(k).lower(): v for k, v in d.items()}
    for k in keys:
        if k.lower() in low and low[k.lower()] not in (None, ""):
            return low[k.lower()]
    return default


def parse_ratio(v):
    if v is None:
        return None
    m = re.search(r"(\d+(?:\.\d+)?)", str(v))
    return float(m.group(1)) if m else None


def iter_companies(items):
    for it in items or []:
        if not isinstance(it, dict):
            continue
        pid = str(pick(it, PID_KEYS, "") or "")
        name = pick(it, NAME_KEYS, "")
        if name:
            yield pid, name, it


# ---------------------------------------------------------------- 数据装载
def load(out_dir):
    """collect.jsonl -> (roots, invests, holders, basics, ups, misses)"""
    roots, invests, holders, basics, ups, misses = {}, {}, {}, {}, [], []
    path = out_dir / "collect.jsonl"
    if not path.exists():
        raise SystemExit(f"未找到 {path}, 请先运行 equity_recon.py 采集")
    for line in path.read_text(encoding="utf-8").splitlines():
        try:
            rec = json.loads(line)
        except Exception:
            continue
        kind = rec.get("kind")
        if kind == "search":
            hit = rec.get("hit")
            if hit and hit.get("pid"):
                roots[str(hit["pid"])] = hit
            else:
                misses.append(("搜索未匹配", rec.get("q", ""), "爱企查与Bing均未命中"))
        elif kind == "invest":
            invests[str(rec.get("pid"))] = rec
        elif kind == "holder":
            holders[str(rec.get("pid"))] = rec
        elif kind == "basic":
            basics[str(rec.get("pid"))] = rec.get("basic") or {}
        elif kind == "up_search":
            if not (rec.get("hit") or {}).get("pid"):
                misses.append(("上溯未匹配", rec.get("q", ""), "未命中"))
        elif kind == "up":
            ups.append(rec)
    return roots, invests, holders, basics, ups, misses


def build_nodes(roots, invests, basics):
    """节点档案: invest条目打底(必有名称), basic记录补全 uscc/法人/状态/行业"""
    nodes = {}

    def ensure(pid, name=None):
        cur = nodes.setdefault(str(pid), {
            "pid": str(pid), "entName": name or "", "legalPerson": "",
            "regCap": "", "openStatus": "", "uscc": "", "entType": "",
            "industry": ""})
        if name and not cur["entName"]:
            cur["entName"] = name
        return cur

    for rec in invests.values():
        for cpid, cname, it in iter_companies(rec.get("items")):
            cur = ensure(cpid, cname)
            if not cur["regCap"]:
                cur["regCap"] = pick(it, CAP_KEYS, "") or ""
    for pid, h in roots.items():
        ensure(pid, h.get("entName"))
    for pid, b in basics.items():
        cur = ensure(pid, b.get("entName"))
        for src, dst in (("legalPerson", "legalPerson"),
                         ("regCapital", "regCap"), ("openStatus", "openStatus"),
                         ("unifiedCode", "uscc"), ("entType", "entType"),
                         ("industry", "industry")):
            v = b.get(src, "")
            if v:
                cur[dst] = v
    return nodes


def kept_edges(roots, invests, basics, cfg):
    """达标持股边. -> (all_e, kept_e, dropped_status)
    比例阈值过滤 + 子公司经营状态排除(状态来自basic, 缺失不排除)"""
    min_ratio = float(cfg.get("min_ratio", 50))
    keep_unknown = bool(cfg.get("keep_unknown_ratio", False))
    ex = cfg.get("exclude_status", ["注销", "吊销"])
    all_e, kept_e, dropped = {}, {}, set()
    for pid, rec in invests.items():
        for cpid, _n, it in iter_companies(rec.get("items")):
            if not cpid or cpid == pid:
                continue
            ratio = parse_ratio(pick(it, RATIO_KEYS))
            k = (pid, cpid)
            if k not in all_e or (ratio or 0) > (all_e[k] or 0):
                all_e[k] = ratio
            ok_ratio = (ratio is None and keep_unknown) or \
                       (ratio is not None and ratio >= min_ratio)
            if not ok_ratio:
                continue
            st = str((basics.get(cpid) or {}).get("openStatus", "") or "")
            if any(p and p in st for p in ex):
                dropped.add(cpid)
                continue
            if k not in kept_e or (ratio or 0) > (kept_e[k] or 0):
                kept_e[k] = ratio
    return all_e, kept_e, dropped


def bfs_levels(root_pid, kept):
    children = defaultdict(list)
    for (p, c), r in kept.items():
        children[p].append((c, r))
    level, parent = {root_pid: 0}, {}
    dq = deque([root_pid])
    while dq:
        cur = dq.popleft()
        for c, r in sorted(children[cur], key=lambda x: -(x[1] or 0)):
            if c not in level:
                level[c] = level[cur] + 1
                parent[c] = (cur, r)
                dq.append(c)
    return level, parent


def chain_of(pid, parent, nodes):
    path = [pid]
    while pid in parent:
        pid = parent[pid][0]
        path.append(pid)
    return " → ".join(nodes.get(p, {}).get("entName", p) for p in reversed(path))


def penetration(root_pid, kept, nodes):
    """从根沿达标控股边的最大穿透持股(路径比例乘积), Kahn拓扑DP。
    -> {pid: (穿透比例, 父节点pid, 该边比例)}"""
    children = defaultdict(list)
    indeg = defaultdict(int)
    pids = {root_pid}
    for (p, c), r in kept.items():
        children[p].append((c, r))
        pids.add(p)
        pids.add(c)
        indeg[c] += 1
    dq = deque([p for p in pids if indeg[p] == 0])
    topo = []
    while dq:
        u = dq.popleft()
        topo.append(u)
        for c, _r in children[u]:
            indeg[c] -= 1
            if indeg[c] == 0:
                dq.append(c)
    best = {root_pid: 1.0}
    link = {}
    for u in topo:
        if u not in best:
            continue
        for c, r in children[u]:
            ratio = (r if r is not None else 50.0) / 100.0
            cand = best[u] * ratio
            if cand > best.get(c, 0.0):
                best[c] = cand
                link[c] = (u, r)
    out = {}
    for pid, v in best.items():
        if pid == root_pid:
            continue
        u, r = link.get(pid, (None, None))
        out[pid] = (round(v * 100, 2), u, r)
    return out


def relation_text(pid, root_pid, link, nodes):
    """白话股权链: '某物流集团控股 -100%-> 泰森控股 -100%-> 本公司'
    link: {child: (parent, 该边比例)}"""
    path = [pid]                       # 本公司 → ... → 根
    cur = pid
    while cur in link:
        cur = link[cur][0]
        path.append(cur)
    path.reverse()                     # 根 → ... → 本公司
    segs = [nodes.get(path[0], {}).get("entName", path[0])]
    for i in range(1, len(path)):
        r = link.get(path[i], (None, None))[1]
        segs.append(f"-{r:g}%->" if r is not None else "-?%->")
        segs.append(nodes.get(path[i], {}).get("entName", path[i]))
    return " ".join(segs)


def core_holder(pid, holders, nodes, graph_pids, all_e):
    """核心控股公司: 股东列表中持股最大者(比例未公示排后); 无股东数据用最大投资方推断"""
    rec = holders.get(pid)
    if rec and rec.get("ok", True) and rec.get("items"):
        ranked = []
        for hpid, hname, it in iter_companies(rec["items"]):
            r = parse_ratio(pick(it, RATIO_KEYS))
            if hname:
                ranked.append((r if r is not None else -1.0, hname, r, hpid))
        if ranked:
            _, name, r, hpid = max(ranked, key=lambda x: x[0])
            return name, r, (bool(hpid) and hpid in graph_pids), "股东列表"
    cands = [(r or 0, p) for (p, c), r in all_e.items() if c == pid]
    if cands:
        r, p = max(cands)
        return (nodes.get(p, {}).get("entName", p), r, p in graph_pids,
                "投资边推断")
    return "", None, False, "无数据"


# ---------------------------------------------------------------- 出表
def build_sheet(ws, title, headers, data):
    last = len(headers) + 1
    ws.sheet_view.showGridLines = False
    ws.column_dimensions["A"].width = 3
    ws.merge_cells(start_row=2, start_column=2, end_row=2, end_column=last)
    c = ws.cell(row=2, column=2, value=title)
    c.font = Font(size=16, color=PRIMARY)
    ws.row_dimensions[2].height = 32
    for ci, h in enumerate(headers, 2):
        cell = ws.cell(row=4, column=ci, value=h)
        cell.fill = PatternFill("solid", fgColor=PRIMARY)
        cell.font = Font(color="FFFFFF", bold=True)
        cell.alignment = Alignment(horizontal="center", vertical="center")
    ws.row_dimensions[4].height = 24
    for i, vals in enumerate(data):
        for ci, v in enumerate(vals, 2):
            cell = ws.cell(row=5 + i, column=ci, value=v)
            cell.fill = PatternFill("solid",
                                    fgColor="FFFFFF" if i % 2 == 0 else GRAY)
            cell.alignment = Alignment(vertical="center", wrap_text=False)
    for ci in range(2, last + 1):
        w = max(14, min(40, len(str(headers[ci - 2])) * 2.4))
        for vals in data:
            if ci - 2 < len(vals):
                w = max(w, min(46, len(str(vals[ci - 2])) * 1.4))
        ws.column_dimensions[get_column_letter(ci)].width = w
    ws.freeze_panes = "C5"


def build_report(out_dir, cfg, out_xlsx):
    roots, invests, holders, basics, ups, misses = load(out_dir)
    nodes = build_nodes(roots, invests, basics)
    all_e, kept, dropped_status = kept_edges(roots, invests, basics, cfg)
    wb = Workbook()

    detail, summary = [], []
    verdict_stat = defaultdict(int)
    for rpid, rhit in roots.items():
        root_name = rhit.get("entName", rpid)
        level, parent = bfs_levels(rpid, kept)
        graph_pids = set(level)
        comp_edges = [(p, c, r) for (p, c), r in kept.items()
                      if p in level and c in level]
        group_sum = defaultdict(float)
        for (p, c), r in all_e.items():
            if p in level and c in level and r:
                group_sum[c] += r
        pen = penetration(rpid, kept, nodes)
        lv_count = defaultdict(int)
        for p, c, r in sorted(comp_edges,
                              key=lambda x: (level.get(x[1], 99), x[1])):
            n = nodes.get(c, {})
            lv = level.get(c, "?")
            if c != rpid:
                lv_count[lv] += 1
            cname, cratio, in_group, src = core_holder(
                c, holders, nodes, graph_pids, all_e)
            note = []
            if src == "投资边推断":
                note.append("核心控股为推断")
            if src == "无数据":
                note.append("无股东数据")
            if c in dropped_status:
                note.append("已剔除(状态)")
            # 穿透持股与SRC判定
            pct, _lp, _lr = pen.get(c, (None, None, None))
            if pct is not None and pct >= 50:
                verdict = f"符合（穿透持股{pct:g}%≥50%）"
                verdict_stat["符合"] += 1
            elif pct is not None:
                verdict = (f"疑似符合（控股链每层≥50%，穿透{pct:g}%<50%，"
                           f"建议按gsxt口径确认）")
                verdict_stat["疑似符合(需确认)"] += 1
            else:
                verdict = "需人工确认（穿透数据缺失）"
                verdict_stat["需人工确认"] += 1
            detail.append([
                root_name, lv, n.get("entName", c),
                n.get("uscc", ""), n.get("legalPerson", ""), n.get("regCap", ""),
                n.get("openStatus", ""), n.get("industry", ""),
                relation_text(c, rpid, {k: v[1:] for k, v in pen.items()},
                              nodes),
                nodes.get(p, {}).get("entName", p),
                f"{r:g}%" if r is not None else "未公示",
                f"{pct:g}%" if pct is not None else "",
                f"{min(group_sum[c], 100):g}%" if group_sum.get(c) else "",
                cname, f"{cratio:g}%" if cratio is not None else "",
                "集团内" if in_group else "外部",
                verdict, "；".join(note),
            ])
        trunc = [rec for rec in invests.values()
                 if rec.get("truncated") and str(rec.get("pid")) in graph_pids]
        summary.append([
            root_name,
            sum(lv_count.values()),
            " / ".join(f"L{k}:{v}" for k, v in sorted(lv_count.items())),
            len(invests.get(rpid, {}).get("items") or []),
            f"{len(trunc)}家截断" if trunc else "",
            "，".join(f"{k}{v}家" for k, v in sorted(verdict_stat.items())),
        ])

    # ---- Sheet0 说明(小白指引) ----
    root_names = [r.get("entName", p) for p, r in roots.items()]
    ts = datetime.now().strftime("%Y-%m-%d")
    guide = [
        ["本表是什么",
         f"{('、'.join(root_names))} 的控股子公司穿透清单：从根企业出发，"
         "每一层都只保留直接持股≥50%的控股关系，逐层下探，"
         f"共{len(detail)}条持股关系。"
         f"数据源：爱企查公开工商信息（{ts}采集），仅供授权安全测试范围评估使用。"],
        ["SRC口径（原文）",
         "以某物流集团SRC为例：\"收录范围包括'某物流集团控股股份有限公司'占股50%以上的资产，"
         "具体占股情况可在国家企业信用信息公示系统（gsxt.gov.cn）中查询，"
         "具体系统级别需根据业务重要程度进行评估。\""],
        ["怎么理解\"占股50%以上\"",
         "两种常见口径：① 直接持股：该公司50%以上股份由集团某公司直接持有；"
         "② 穿透持股：把整条控股链的比例相乘（如100%×80%=80%）。"
         "本表两种都给了：\"直接持股比例\"看口径①，\"链路穿透持股(估算)\"看口径②。"],
        ["SRC范围判定列怎么读",
         "符合（穿透持股≥50%）= 按穿透口径稳在收录范围内；"
         "疑似符合 = 每层控股都≥50%（控股链口径符合），但链路相乘低于50%，"
         "这类建议提交前到 gsxt.gov.cn 按官方口径确认；"
         "需人工确认 = 数据缺失，请人工核查。"],
        ["怎么去官方核对（gsxt.gov.cn）",
         "打开 gsxt.gov.cn → 搜索框输入公司全称 → 进入企业页面 → "
         "\"股东信息\"栏查看各股东出资比例；对深层公司沿\"与根企业的股权链\""
         "逐层上查，把每层比例相乘即穿透持股。官方数据以 gsxt 为准。"],
        ["\"与根企业的股权链\"列",
         "如：某物流集团控股股份有限公司 -100%-> 深圳某物流集团泰森控股（集团）有限公司"
         " -100%-> 某物流集团有限公司，意思是链上每家都以下方比例持有下一家。"],
        ["\"核心控股公司\"列",
         "该公司所有股东中持股最大的一个（可能是集团内公司、外部公司或自然人），"
         "用于快速判断真正控制方；\"集团内\"=该控股方在本次穿透图内，"
         "\"外部\"=控股方不在图内（注意此类资产归属需谨慎评估）。"],
        ["已剔除内容",
         "经营状态为注销/吊销的公司（不在收录范围）；"
         "单层直接持股<50%的参股投资（不在控股链上）。"],
        ["数据限制",
         "① 免费数据源对单公司超过200条对外投资可能截断（汇总表有标记）；"
         "② 深层(L3/L4)公司未采统一社会信用代码/法人等详情，名称与持股比例完整；"
         "③ 比例\"未公示\"表示工商信息未披露具体比例。"],
        ["相关文件",
         "原始数据 output*/collect.jsonl；工具使用说明见同目录 使用说明.md；"
         "重新出表（改阈值）：py make_excel.py --dir output_sf --min-ratio 25。"],
    ]
    ws0 = wb.active
    ws0.title = "说明"
    build_sheet(ws0, "报表使用说明（先读我）", ["项目", "说明"], guide)
    ws0.column_dimensions[get_column_letter(3)].width = 100
    for i in range(len(guide)):
        ws0.cell(row=5 + i, column=3).alignment = Alignment(
            vertical="top", wrap_text=True)
        ws0.row_dimensions[5 + i].height = 46

    ws1 = wb.create_sheet("子公司明细")
    build_sheet(ws1, "控股子公司明细（每层直接持股≥50%的控股链）",
                ["根企业", "层级", "子公司名称", "统一社会信用代码", "法定代表人",
                 "注册资本", "经营状态", "行业", "与根企业的股权链",
                 "直接母公司(集团内)", "直接持股比例", "链路穿透持股(估算)",
                 "集团内直接持股合计", "核心控股公司", "核心持股比例",
                 "核心控股方归属", "SRC范围判定", "备注"],
                detail)

    ws2 = wb.create_sheet("集团汇总")
    build_sheet(ws2, "集团规模汇总",
                ["根企业", "达标子公司数", "分层统计", "根对外投资条数",
                 "数据完整性", "SRC判定统计"],
                summary)

    up_rows = []
    for rec in ups:
        hit = rec.get("hit") or {}
        for ch in rec.get("chains") or []:
            up_rows.append([rec.get("q", ""), hit.get("entName", ""),
                            hit.get("pid", ""), " → ".join(ch),
                            ch[-1] if ch else ""])
    if up_rows:
        ws3 = wb.create_sheet("向上股权链")
        build_sheet(ws3, "向上股权链（至自然人/实控人）",
                    ["查询单位", "工商名称", "pid", "股权链", "链末(疑似实控人)"],
                    up_rows)

    miss_rows = [["搜索未匹配", m[1], m[2]] for m in misses]
    for pid, rec in holders.items():
        if not rec.get("ok", True) and not rec.get("items"):
            miss_rows.append(["股东获取失败", nodes.get(pid, {}).get("entName", pid),
                              "接口不可用或被拦截"])
    if miss_rows:
        ws4 = wb.create_sheet("未匹配与失败")
        build_sheet(ws4, "未匹配与失败清单", ["类型", "对象", "说明"], miss_rows)

    for ws_ in wb.worksheets:
        ws_.page_setup.orientation = "landscape"
        ws_.page_setup.paperSize = ws_.PAPERSIZE_A4
        ws_.page_setup.fitToWidth = 1
        ws_.page_setup.fitToHeight = 0
        ws_.sheet_properties.pageSetUpPr = PageSetupProperties(fitToPage=True)

    wb.properties.creator = "equity_recon"
    out = Path(out_xlsx)
    try:
        wb.save(out)
    except PermissionError:
        out = out.with_name(out.stem + "_v2" + out.suffix)
        wb.save(out)
        print(f"[!] 原文件被占用, 另存为 {out.name}")
    print(f"[+] 报表: {out.resolve()}")
    print(f"    明细 {len(detail)} 行 | 根企业 {len(roots)} | 上溯链 {len(up_rows)} | "
          f"异常 {len(miss_rows)}")
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dir", default="output", help="采集输出目录(默认 output)")
    ap.add_argument("--min-ratio", type=float, help="临时覆盖持股阈值%%")
    ap.add_argument("--depth", type=int, help="临时覆盖层数(只能小于等于已爬深度)")
    ap.add_argument("--out", help="输出xlsx路径")
    args = ap.parse_args()

    cfg = json.loads((BASE / "config.json").read_text(encoding="utf-8"))
    if args.min_ratio is not None:
        cfg["min_ratio"] = args.min_ratio
    if args.depth is not None:
        cfg["depth"] = args.depth

    out_dir = BASE / args.dir
    ts = datetime.now().strftime("%m%d_%H%M")
    out_xlsx = Path(args.out) if args.out else \
        BASE / f"股权穿透报表_{out_dir.name}_{ts}.xlsx"
    build_report(out_dir, cfg, out_xlsx)


if __name__ == "__main__":
    main()
