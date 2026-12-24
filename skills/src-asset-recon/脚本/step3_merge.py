# -*- coding: utf-8 -*-
"""step3_merge — 步骤③结果标准化出表(通用版)

把 beian_recon 双遍网站 + APP/小程序 采集结果合并去重, 叠加 SRC公示直入域名,
并回填 ④资产数/⑤指纹数/采集状态, 输出:
  步骤③输出/{src}_备案资产清单.xlsx   (根域名清单/APP小程序清单/汇总)
  步骤③输出/{src}_步骤④种子域名.txt   (④的输入)

用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/step3_merge.py --src 某电商SaaS \
      --web-r1 beian_recon_final/output_yz_web_r1 \
      --web-r2 beian_recon_final/output_yz_web_r2 \
      --ap      beian_recon_final/output_yz_ap \
      --public-seeds 公示域名.txt            (可选: 每行一个域名, SRC公示但ICP未覆盖)

约定: ④⑤输出存在时自动回填采集状态(步骤④输出/{src}_Web资产URL.json,
步骤⑤输出/{src}_指纹识别结果.xlsx), 不存在则状态列留空, 后续重跑即可补。
"""
import argparse
import json
import os
import re
from collections import Counter

import openpyxl
from openpyxl.styles import Alignment, Font, PatternFill

ROOT = os.getcwd()
SUF2 = {"com.cn": 2, "net.cn": 2, "com.hk": 2, "org.cn": 2, "gov.cn": 2}


def root_of(u):
    h = re.sub(r"^[a-z]+://", "", (u or "")).split("/")[0].split(":")[0].lower().strip(".")
    if not h or h.replace(".", "").isdigit():
        return ""
    p = h.split(".")
    n = SUF2.get(".".join(p[-2:]), 1)
    return ".".join(p[-(n + 1):])


def load_jsonl(p):
    if p and os.path.exists(os.path.join(p, "batch_results.jsonl")):
        return [json.loads(l) for l in open(os.path.join(p, "batch_results.jsonl"), encoding="utf-8") if l.strip()]
    return []


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True, help="SRC名(中文, 用于文件命名)")
    ap.add_argument("--web-r1", default="", help="网站第一遍输出目录")
    ap.add_argument("--web-r2", default="", help="网站第二遍输出目录")
    ap.add_argument("--ap", default="", help="APP/小程序输出目录")
    ap.add_argument("--public-seeds", default="", help="SRC公示域名清单(每行一个)")
    ap.add_argument("--icp-seeds", default="", help='ICP主体号反查补充域名(FOFA交叉验证发现, icp="号" 语法)')
    ap.add_argument("--public-note", default="SRC公示域名, 属SRC资产(公示即收录)")
    a = ap.parse_args()

    web = load_jsonl(a.web_r1) + load_jsonl(a.web_r2)
    apd = load_jsonl(a.ap)
    assert web or apd, "至少提供一路采集结果(--web-r1/--ap)"

    dom = {}
    for r in web:
        d = (r.get("域名") or "").strip().lower()
        if not d:
            continue
        rec = dom.setdefault(d, {
            "域名": d, "备案号": r.get("备案号", ""), "主办单位": r.get("主办单位", ""),
            "更新日期": r.get("更新时间", ""), "来源": "ICP反查", "记录数": 0,
            "备注": f'单位[{r.get("单位","")}]'})
        rec["记录数"] += 1

    n_pub = 0
    if a.public_seeds and os.path.exists(a.public_seeds):
        for d in open(a.public_seeds, encoding="utf-8"):
            d = d.strip().lower()
            if d and d not in dom:
                dom[d] = {"域名": d, "备案号": "", "主办单位": "(备案主体待核)", "更新日期": "",
                          "来源": "SRC公示直入", "记录数": 0, "备注": a.public_note}
                n_pub += 1
    n_icp = 0
    if a.icp_seeds and os.path.exists(a.icp_seeds):
        for d in open(a.icp_seeds, encoding="utf-8"):
            d = d.strip().lower()
            if d and d not in dom:
                dom[d] = {"域名": d, "备案号": "", "主办单位": "(备案官网单位查询未列出)", "更新日期": "",
                          "来源": "ICP主体号反查(FOFA)", "记录数": 0,
                          "备注": "FOFA按备案主体号反查命中(icp=语法), 建议人工抽验归属"}
                n_icp += 1
    seeds = sorted(dom.values(), key=lambda x: (x["来源"] == "ICP反查", x["域名"]))

    mob = {}
    for r in apd:
        if r.get("分类") not in ("APP", "小程序", "快应用"):
            continue
        k = (r.get("备案号", ""), r.get("名称") or r.get("服务名称") or "")
        if not any(k):
            continue
        mob.setdefault(k, {"分类": r.get("分类", ""),
                           "服务名称": r.get("名称") or r.get("服务名称") or "",
                           "备案号": r.get("备案号", ""), "主办单位": r.get("主办单位", ""),
                           "更新日期": r.get("更新时间", ""), "单位": r.get("单位", "")})
    mobiles = sorted(mob.values(), key=lambda x: (x["分类"], x["服务名称"]))

    # ④/⑤ 回填
    q4 = {}
    p4 = os.path.join(ROOT, "步骤④输出", f"{a.src}_Web资产URL.json")
    if os.path.exists(p4):
        for r in json.load(open(p4, encoding="utf-8")):
            rt = root_of(r.get("host") or "")
            if rt:
                q4[rt] = q4.get(rt, 0) + 1
    q5 = {}
    p5 = os.path.join(ROOT, "步骤⑤输出", f"{a.src}_指纹识别结果.xlsx")
    if os.path.exists(p5):
        wb5 = openpyxl.load_workbook(p5, read_only=True)
        ws5 = wb5["指纹识别结果"]
        hdr = [c.value for c in next(ws5.iter_rows(max_row=1))]
        iu = hdr.index("URL")
        for row in ws5.iter_rows(min_row=2, values_only=True):
            rt = root_of(row[iu] if row[iu] else "")
            if rt:
                q5[rt] = q5.get(rt, 0) + 1

    def status_of(d):
        x, f = q4.get(d, 0), q5.get(d, 0)
        if x and f:
            return "✓已完成采集+指纹", x, f
        if x:
            return "✓已采集(扫描时无存活)", x, f
        if p4 and os.path.exists(p4):
            return "已查询·近6月无存活记录", 0, 0
        return "", 0, 0

    wb = openpyxl.Workbook()
    s1 = wb.active
    s1.title = "根域名清单"
    s1.append(["根域名", "ICP备案号", "主办单位", "更新日期", "来源", "记录数",
               "④资产数", "⑤指纹数", "采集状态", "备注"])
    for r in seeds:
        st, x, f = status_of(r["域名"])
        s1.append([r["域名"], r["备案号"], r["主办单位"], r["更新日期"], r["来源"],
                   r["记录数"], x, f, st, r["备注"]])
    s2 = wb.create_sheet("APP小程序清单")
    s2.append(["分类", "服务名称", "ICP备案号", "主办单位", "审核日期", "查询单位"])
    for r in mobiles:
        s2.append([r["分类"], r["服务名称"], r["备案号"], r["主办单位"], r["更新日期"], r["单位"]])
    s3 = wb.create_sheet("汇总")
    s3.append([f"{a.src}SRC 步骤③ 备案资产清单"])
    s3.append([])
    s3.append(["公式", "种子 = ICP反查 ∪ SRC公示 − 黑名单"])
    s3.append(["网站轮次", f"r1={len(load_jsonl(a.web_r1))}条 r2={len(load_jsonl(a.web_r2))}条 (双遍收敛官网随机漏检)"])
    s3.append(["根域名种子", f"{len(seeds)} = ICP反查{len(seeds)-n_pub-n_icp} + SRC公示直入{n_pub} + ICP主体号反查{n_icp}"])
    s3.append(["APP/小程序", f"{len(mobiles)}条 " + str(dict(Counter(m['分类'] for m in mobiles)))])

    for sh in (s1, s2):
        for c in sh[1]:
            c.font = Font(bold=True, color="FFFFFF")
            c.fill = PatternFill("solid", fgColor="305496")
            c.alignment = Alignment(horizontal="center")
    for col, w in zip("ABCDEFGHIJ", [26, 24, 40, 14, 14, 8, 10, 10, 24, 42]):
        s1.column_dimensions[col].width = w
    for col, w in zip("ABCDEF", [10, 32, 24, 32, 14, 32]):
        s2.column_dimensions[col].width = w
    s1.freeze_panes = s2.freeze_panes = "A2"

    os.makedirs(os.path.join(ROOT, "步骤③输出"), exist_ok=True)
    dst = os.path.join(ROOT, "步骤③输出", f"{a.src}_备案资产清单.xlsx")
    wb.save(dst)
    with open(os.path.join(ROOT, "步骤③输出", f"{a.src}_步骤④种子域名.txt"), "w", encoding="utf-8") as f:
        f.write("\n".join(r["域名"] for r in seeds) + "\n")
    print(f"saved: {dst}")
    print(f"根域名: {len(seeds)} (公示直入{n_pub}) | APP/小程序: {len(mobiles)}")
    for r in seeds:
        print(" SEED", r["域名"], r["来源"])


if __name__ == "__main__":
    main()
