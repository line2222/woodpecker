# -*- coding: utf-8 -*-
"""生成 3 子表 Excel 报表: 根域名 / 小程序 / APP

- 独立使用: py merge.py && py make_excel.py  (读 merged_results.json)
- 被 beian_recon.py 自动调用: 采集结束直接出表, 无需单独执行
"""
import json
import re
import sys
import os
from pathlib import Path

from openpyxl import Workbook
from openpyxl.styles import Alignment, Border, Font, PatternFill, Side
from tldextract import extract as tld_ex

BASE = Path(__file__).parent

# ---------- 样式(优先用设计系统base.py, 无则内置精简版) ----------
try:
    XLSX_SKILL_DIR = (r"<用户目录>\<用户名>\.zcode\cli\plugins\cache"
                      r"\zcode-plugins-official\document-skills\0.1.4\skills\xlsx")
    for sub in [XLSX_SKILL_DIR, os.path.join(XLSX_SKILL_DIR, "templates")]:
        if sub not in sys.path:
            sys.path.insert(0, sub)
    from base import (setup_sheet, style_header_row, style_data_row,
                      style_total_row, auto_fit_columns, auto_fit_row_heights,
                      align_number)
except Exception:
    setup_sheet = style_header_row = style_data_row = style_total_row = None
    auto_fit_columns = auto_fit_row_heights = align_number = None

PRIMARY, LIGHT, GRAY = "1B2A4A", "D6E4F0", "F7F7F5"


def _fallback_sheet(ws, title, headers, data):
    """无设计系统依赖的精简样式。"""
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
        cell.font = Font(color="FFFFFF")
        cell.alignment = Alignment(horizontal="center", vertical="center")
    ws.row_dimensions[4].height = 26
    for i, vals in enumerate(data):
        for ci, v in enumerate(vals, 2):
            cell = ws.cell(row=5 + i, column=ci, value=v)
            cell.fill = PatternFill("solid", fgColor="FFFFFF" if i % 2 == 0 else GRAY)
            cell.alignment = Alignment(vertical="center")
    for ci, w in enumerate([6] + [max(12, len(str(h)) * 2.2) for h in headers], 2):
        ws.column_dimensions[chr(64 + ci)].width = w


def build_sheet(ws, title, headers, data):
    if setup_sheet is None:
        return _fallback_sheet(ws, title, headers, data)
    last_col = len(headers) + 1
    setup_sheet(ws, title=title, last_col=last_col)
    for ci, h in enumerate(headers, start=2):
        ws.cell(row=4, column=ci, value=h)
    style_header_row(ws, row_num=4, col_start=2, col_end=last_col)
    for i, vals in enumerate(data):
        rn = 5 + i
        for ci, v in enumerate(vals, start=2):
            ws.cell(row=rn, column=ci, value=v)
        style_data_row(ws, row_num=rn, col_start=2, col_end=last_col, row_index=i)
        ws.cell(row=rn, column=2).alignment = align_number()
        ws.cell(row=rn, column=last_col).alignment = Alignment(
            horizontal="center", vertical="center")
    if data:
        tr = 5 + len(data)
        ws.cell(row=tr, column=2, value="合计")
        ws.cell(row=tr, column=3, value=f"{len(data)} 条")
        style_total_row(ws, row_num=tr, col_start=2, col_end=last_col)
    auto_fit_columns(ws, min_width=10, max_width=36, header_row=4, data_start_row=5)
    auto_fit_row_heights(ws, header_row=4, data_start_row=5)


def is_ip(d):
    return bool(re.match(r"^\d{1,3}(\.\d{1,3}){3}\.?$", d.strip()))


def build_report(records, out_path):
    """records: merged_results 同构的 dict 列表 -> 生成3子表xlsx到 out_path。"""
    # 过滤无备案号的脏数据
    rows = [r for r in records if (r.get("备案号") or "").strip()]
    wb = Workbook()

    # ---- Sheet1 根域名
    roots = {}
    for r in rows:
        for d in (r.get("域名") or "").replace("；", ";").split(";"):
            d = d.strip()
            if not d or is_ip(d):
                continue
            e = tld_ex(d)
            if not e.domain:
                continue
            rt = f"{e.domain}.{e.suffix}"
            g = roots.setdefault(rt, {"单位": r.get("主办单位", ""),
                                      "性质": r.get("主办单位性质", ""),
                                      "主体备案号": r.get("主体备案号", ""),
                                      "日期": ""})
            if r.get("主办单位性质") and not g["性质"]:
                g["性质"] = r["主办单位性质"]
            if r.get("主体备案号") and not g["主体备案号"]:
                g["主体备案号"] = r["主体备案号"]
            if (r.get("更新时间") or "") > g["日期"]:
                g["日期"] = r["更新时间"]

    root_data = [[i + 1, rt, g["主体备案号"], g["性质"], g["单位"], g["日期"]]
                 for i, (rt, g) in enumerate(sorted(roots.items()))]
    ws1 = wb.active
    ws1.title = "根域名"
    build_sheet(ws1, "根域名清单（按 eTLD+1 归并）",
                ["序号", "根域名", "ICP备案号", "主办单位性质", "主办单位名称",
                 "审核通过日期"],
                root_data)

    # ---- Sheet2/3 小程序 & APP (业务键去重, 保留有服务名称的版本)
    for sheet_name, cat, lic_header in (("小程序", "小程序", "ICP备案"),
                                        ("APP", "APP", "ICP备案/许可证号")):
        best = {}
        for r in rows:
            if r.get("分类") != cat:
                continue
            key = (r.get("备案号", ""), r.get("单位", ""))
            old = best.get(key)
            name = r.get("名称", r.get("服务名称", ""))
            if old is None or (not old.get("名称")) and name:
                r = dict(r, 名称=name)
                best[key] = r
        sub = sorted(best.values(), key=lambda r: r.get("单位", ""))
        data = [[i + 1, r.get("备案号", ""), r.get("主办单位", ""),
                 r.get("更新时间", ""), r.get("主办单位性质", ""),
                 r.get("名称", "")]
                for i, r in enumerate(sub)]
        ws = wb.create_sheet(sheet_name)
        build_sheet(ws, f"{sheet_name}备案清单",
                    ["序号", lic_header, "主办单位名称", "审核通过日期",
                     "主办单位性质", "服务名称"],
                    data)

    from openpyxl.worksheet.properties import PageSetupProperties
    for ws_ in wb.worksheets:
        ws_.page_setup.orientation = "landscape"
        ws_.page_setup.paperSize = ws_.PAPERSIZE_A4
        ws_.page_setup.fitToWidth = 1
        ws_.page_setup.fitToHeight = 0
        ws_.sheet_properties.pageSetUpPr = PageSetupProperties(fitToPage=True)
        ws_.print_options.horizontalCentered = True

    wb.properties.creator = "Z.ai"
    out = Path(out_path)
    try:
        wb.save(out)
    except PermissionError:
        out = out.with_name(out.stem + "_v2" + out.suffix)
        wb.save(out)
        print(f"[!] 原文件被占用(WPS/Excel已打开), 另存为 {out.name}")
    print(f"[+] 报表: {out.resolve()}")
    return out


def main():
    src = BASE / "merged_results.json"
    if not src.exists():
        raise SystemExit("未找到 merged_results.json, 请先运行: py merge.py")
    rows = json.loads(src.read_text(encoding="utf-8"))
    out = build_report(rows, BASE / "备案资产报表.xlsx")
    print(f"根域名表 {out.stem}: "
          f"小程序 {sum(1 for r in rows if r.get('分类') == '小程序')} | "
          f"APP {sum(1 for r in rows if r.get('分类') == 'APP')}")


if __name__ == "__main__":
    main()
