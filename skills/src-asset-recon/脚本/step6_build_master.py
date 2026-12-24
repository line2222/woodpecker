# -*- coding: utf-8 -*-
"""step6_build_master — 步骤⑥: 一SRC一张汇总大表(总览+①~⑤多sheet) 配置驱动版

输入(全部由前序步骤产出):
  步骤⑥输入/{src}_总览配置.json   <- ZCode 按步骤①结论+各步统计填写(格式见下)
  步骤②输出/{src}_单位名称清单.xlsx        [sheet: L1单位清单]
  步骤③输出/{src}_备案资产清单.xlsx        [sheets: 根域名清单/APP小程序清单]
  步骤④输出/{src}_Web资产URL.csv
  步骤⑤输出/{src}_指纹识别结果.xlsx        [sheet: 指纹识别结果]

输出: 步骤⑥输出/{src}_SRC资产汇总大表.xlsx

总览配置.json 格式:
{
  "src": "某电商SaaS",
  "scope": {  // 对应①的结论, 全部为字符串, 可省略键
    "类型判定": "...", "收录范围": "...", "不收录(黑名单)": "...",
    "直接提供资产": "...", "给步骤②": "...", "依据": "...", "存疑项": "...", "备注": "..."
  },
  "stats": [  // 总览统计行, 按序显示
    ["①类型判定", "..."], ["②单位名称", "..."], ["③根域名种子", "..."],
    ["④Web资产URL", "..."], ["⑤指纹识别", "..."]
  ],
  "sheet2_name": "L1单位清单"   // ②输出的主sheet名, 默认 L1单位清单
}

用法(工作区根目录): py -X utf8 SRC资产收集工具包/脚本/step6_build_master.py 某电商SaaS
"""
import csv
import json
import sys
from pathlib import Path

import openpyxl
from openpyxl.styles import Alignment, Border, Font, PatternFill, Side
from openpyxl.utils import get_column_letter

ROOT = Path.cwd()
OUT = ROOT / "步骤⑥输出"
OUT.mkdir(exist_ok=True)

HDR_FILL = PatternFill('solid', fgColor='1A4D8F')
HDR_FONT = Font(name='微软雅黑', size=10, bold=True, color='FFFFFF')
SEC_FONT = Font(name='微软雅黑', size=10, bold=True, color='1A4D8F')
BODY = Font(name='微软雅黑', size=9)
THIN = Side(style='thin', color='D9D9D9')
BORDER = Border(left=THIN, right=THIN, top=THIN, bottom=THIN)


def _style_rows(ws, rows):
    ncol = max(len(r) for r in rows)
    for c in range(1, ncol + 1):
        cell = ws.cell(row=1, column=c)
        cell.fill, cell.font, cell.border = HDR_FILL, HDR_FONT, BORDER
        cell.alignment = Alignment(horizontal='center', vertical='center', wrap_text=True)
    for r in range(2, len(rows) + 1):
        for c in range(1, ncol + 1):
            cell = ws.cell(row=r, column=c)
            cell.font, cell.border = BODY, BORDER
    for c in range(1, ncol + 1):
        w = max(len(str(ws.cell(row=rr, column=c).value or '')) for rr in
                range(1, min(len(rows), 60) + 1))
        ws.column_dimensions[get_column_letter(c)].width = min(max(w + 2, 8), 45)
    ws.freeze_panes = 'A2'
    ws.auto_filter.ref = f'A1:{get_column_letter(ncol)}{len(rows)}'


def copy_sheet_from(src_wb, src_name, ws):
    rows = [['' if v is None else v for v in row] for row in src_wb[src_name].iter_rows(values_only=True)]
    if not rows:
        return 0
    for r in rows:
        ws.append(r)
    _style_rows(ws, rows)
    return len(rows) - 1


def copy_csv(src, ws):
    rows = list(csv.reader(open(src, encoding='utf-8-sig')))
    for r in rows:
        ws.append(r)
    _style_rows(ws, rows)
    return len(rows) - 1


def build(src):
    cfgp = ROOT / '步骤⑥输入' / f'{src}_总览配置.json'
    cfg = json.loads(cfgp.read_text(encoding='utf-8'))
    scope = cfg.get('scope', {})
    stats = cfg.get('stats', [])

    wb = openpyxl.Workbook()
    ov = wb.active
    ov.title = '总览'
    ov['A1'] = f'{src}SRC 资产信息收集汇总大表'
    ov['A1'].font = Font(name='微软雅黑', size=14, bold=True)
    ov['A2'] = '流程：①范围解读→②公司名称→③备案→④FOFA→⑤指纹 ｜ 生成: ' + cfg.get('date', '')
    ov['A2'].font = Font(name='微软雅黑', size=9, color='808080')
    r = 4
    for k, v in stats:
        ov.cell(row=r, column=1, value=k).font = SEC_FONT
        ov.cell(row=r, column=2, value=v).font = BODY
        r += 1
    r += 1
    ov.cell(row=r, column=1, value='各子表说明').font = Font(name='微软雅黑', size=11, bold=True)
    r += 1
    for line in ['①范围解读：收录/不收录/口径/依据原文出处',
                 '②单位名称：股权穿透(≥50%/全资) + SRC点名补集 − 黑名单 − 注销',
                 '③备案资产：根域名种子(ICP∪公示−黑名单, 含采集状态) + APP/小程序备案',
                 '④Web资产：FOFA(近6月/排CDN/有效状态码/断点累积) URL清单',
                 '⑤指纹识别：TscanPlus v3.5.0 -m url -finger tiny 结果']:
        ov.cell(row=r, column=1, value='· ' + line).font = BODY
        r += 1
    ov.column_dimensions['A'].width = 18
    ov.column_dimensions['B'].width = 95

    ws1 = wb.create_sheet('①范围解读')
    ws1.append(['项目', '内容'])
    for k, v in scope.items():
        ws1.append([k, v])
    for c in (1, 2):
        ws1.cell(row=1, column=c).fill = HDR_FILL
        ws1.cell(row=1, column=c).font = HDR_FONT
        ws1.cell(row=1, column=c).border = BORDER
    for rr in range(2, ws1.max_row + 1):
        for c in (1, 2):
            ws1.cell(row=rr, column=c).font = BODY
            ws1.cell(row=rr, column=c).border = BORDER
            ws1.cell(row=rr, column=c).alignment = Alignment(vertical='top', wrap_text=True)
    ws1.column_dimensions['A'].width = 16
    ws1.column_dimensions['B'].width = 100

    ws2 = wb.create_sheet('②单位名称')
    f2 = ROOT / '步骤②输出' / f'{src}_单位名称清单.xlsx'
    src2 = openpyxl.load_workbook(f2, read_only=True)
    n2 = copy_sheet_from(src2, cfg.get('sheet2_name', 'L1单位清单'), ws2)
    if '分支机构清单' in src2.sheetnames:
        copy_sheet_from(src2, '分支机构清单', wb.create_sheet('②分支机构'))

    f3 = ROOT / '步骤③输出' / f'{src}_备案资产清单.xlsx'
    src3 = openpyxl.load_workbook(f3, read_only=True)
    n3 = copy_sheet_from(src3, '根域名清单', wb.create_sheet('③备案-根域名'))
    n3b = copy_sheet_from(src3, 'APP小程序清单', wb.create_sheet('③备案-APP小程序'))

    n4 = copy_csv(ROOT / '步骤④输出' / f'{src}_Web资产URL.csv', wb.create_sheet('④Web资产URL'))

    f5 = ROOT / '步骤⑤输出' / f'{src}_指纹识别结果.xlsx'
    if f5.exists():
        n5 = copy_sheet_from(openpyxl.load_workbook(f5, read_only=True), '指纹识别结果',
                             wb.create_sheet('⑤指纹识别'))
    else:
        ws5 = wb.create_sheet('⑤指纹识别')
        ws5['A1'] = '未执行(⑤输出不存在)'
        ws5['A1'].font = Font(name='微软雅黑', size=10, color='C00000')
        n5 = 0

    dst = OUT / f'{src}_SRC资产汇总大表.xlsx'
    wb.save(dst)
    print(f'{src}: 总表 -> {dst}')
    print(f'   ②{n2} ③{n3}+{n3b} ④{n4} ⑤{n5}')


if __name__ == '__main__':
    for src in (sys.argv[1].split(',') if len(sys.argv) > 1 else []):
        build(src)
    print('done')
