# -*- coding: utf-8 -*-
"""icp_recon — 步骤③ ICP备案查询（Rainbow_ICP 本地OCR，无需代理）

用法(工作区根目录):
    py -X utf8 SRC资产收集工具包/脚本/icp_recon.py --src 某集团
    py -X utf8 SRC资产收集工具包/脚本/icp_recon.py --units 单位名单.txt --types 1,6,7,8

输入(二选一):
    --units 文件            每行一个工商全称
    步骤②输出/{src}_单位名称清单.xlsx 的「L1单位清单」sheet(兼容 sheet2 name)
产物:
    步骤③输出/{src}_备案资产清单.xlsx   [根域名清单 / APP小程序清单]
    步骤③输出/{src}_icp原始输出_type{t}.txt
    步骤③输出/{src}_icp域名.txt
    步骤③输出/{src}_步骤④种子域名.txt   (与既有种子取并集, 供④使用)
说明:
    调用内置 Rainbow_ICP(main.py, 本地 OpenCV 滑块 OCR, 直查工信部), 不需要代理池。
    类型: 网站=1 APP=6 小程序=7 快应用=8; 默认 1,6,7,8
    合规: 仅查询公开备案信息; 频率由工具内置; 仅用于授权项目。
"""
import argparse
import re
import subprocess
import sys
import time
from pathlib import Path

import openpyxl
from openpyxl.styles import Alignment, Border, Font, PatternFill, Side

ROOT = Path.cwd()
TOOL_DIR = Path(__file__).resolve().parent / "ICP查询"
MAIN = TOOL_DIR / "main.py"
ANSI = re.compile(r"\x1b\[[0-9;]*[A-Za-z]")
RE_ROW = re.compile(r"^\[\d+\]\s+(.+?)\s+(\S*ICP备\S+)\s+(\S+)\s+(.+?)\s*$")

HDR_FILL = PatternFill('solid', fgColor='1A4D8F')
HDR_FONT = Font(name='微软雅黑', size=10, bold=True, color='FFFFFF')
BODY = Font(name='微软雅黑', size=9)
THIN = Side(style='thin', color='D9D9D9')
BORDER = Border(left=THIN, right=THIN, top=THIN, bottom=THIN)


def style(ws, ncol):
    for c in range(1, ncol + 1):
        cell = ws.cell(row=1, column=c)
        cell.fill, cell.font, cell.border = HDR_FILL, HDR_FONT, BORDER
        cell.alignment = Alignment(horizontal='center', vertical='center', wrap_text=True)
    for r in range(2, ws.max_row + 1):
        for c in range(1, ncol + 1):
            ws.cell(row=r, column=c).font = BODY
            ws.cell(row=r, column=c).border = BORDER
            ws.cell(row=r, column=c).alignment = Alignment(vertical='top', wrap_text=True)


def load_units(src, units_file):
    if units_file:
        p = Path(units_file)
        return [l.strip() for l in p.read_text(encoding='utf-8').splitlines() if l.strip()]
    f = ROOT / '步骤②输出' / f'{src}_单位名称清单.xlsx'
    if not f.exists():
        sys.exit(f'[凭证/输入] 缺 {f}，或用 --units 指定名单文件')
    wb = openpyxl.load_workbook(f, read_only=True)
    ws = wb['L1单位清单'] if 'L1单位清单' in wb.sheetnames else wb[wb.sheetnames[0]]
    units = []
    for row in ws.iter_rows(min_row=2, values_only=True):
        if row and row[1]:
            units.append(str(row[1]).strip())
    return units


def run_type(units, t, src, outdir):
    uf = outdir / f'_units_{t}.txt'
    uf.write_text('\n'.join(units) + '\n', encoding='utf-8')
    raw = outdir / f'{src}_icp原始输出_type{t}.txt'
    cmd = [sys.executable, '-X', 'utf8', str(MAIN), '-f', str(uf), '-type', str(t)]
    print(f'[③] type={t} 查询 {len(units)} 个单位 ...', flush=True)
    r = subprocess.run(cmd, cwd=str(TOOL_DIR), capture_output=True, text=True,
                       encoding='utf-8', errors='replace', timeout=7200)
    txt = r.stdout or ''
    raw.write_text(txt, encoding='utf-8')
    items = []
    for line in txt.splitlines():
        m = RE_ROW.match(ANSI.sub('', line).strip())
        if m:
            items.append(m.groups())
    print(f'    -> 解析 {len(items)} 条 (退出码 {r.returncode})', flush=True)
    return items


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--src', required=True)
    ap.add_argument('--units', default='')
    ap.add_argument('--types', default='1,6,7,8')
    a = ap.parse_args()
    types = [int(x) for x in a.types.split(',') if x.strip()]

    outdir = ROOT / '步骤③输出'
    outdir.mkdir(exist_ok=True)
    units = load_units(a.src, a.units)
    if not units:
        sys.exit('[输入] 单位名单为空')
    print(f'[③] {a.src}: 单位 {len(units)} 个, 类型 {types}')

    web, apps, minis, quick = [], [], [], []
    for t in types:
        items = run_type(units, t, a.src, outdir)
        {'1': web, '6': apps, '7': minis, '8': quick}.get(str(t), []).extend(items)
        time.sleep(2)

    # 写 xlsx
    wb = openpyxl.Workbook()
    ws = wb.active
    ws.title = '根域名清单'
    ws.append(['序号', '根域名', '备案号', '主办单位', '来源', '采集状态', '备注'])
    for i, (name, no, typ, unit) in enumerate(web, 1):
        ws.append([i, name.lower(), no, unit, 'ICP反查(Rainbow_ICP/工信部)', '已采集', '网站备案'])
    style(ws, 7)
    for i, w in enumerate([6, 24, 24, 32, 30, 12, 20], 1):
        ws.column_dimensions[openpyxl.utils.get_column_letter(i)].width = w

    ws2 = wb.create_sheet('APP小程序清单')
    ws2.append(['序号', '分类', '名称', '备案号', '主办单位'])
    n = 0
    for cat, items in (('APP', apps), ('小程序', minis), ('快应用', quick)):
        for name, no, typ, unit in items:
            n += 1
            ws2.append([n, cat, name, no, unit])
    style(ws2, 5)
    for i, w in enumerate([6, 10, 38, 26, 32], 1):
        ws2.column_dimensions[openpyxl.utils.get_column_letter(i)].width = w

    dst = outdir / f'{a.src}_备案资产清单.xlsx'
    wb.save(dst)
    print(f'[③] 备案表 -> {dst}')

    icp_domains = sorted({x[0].lower() for x in web})
    (outdir / f'{a.src}_icp域名.txt').write_text('\n'.join(icp_domains) + '\n', encoding='utf-8')
    print(f'[③] ICP域名 {len(icp_domains)} 个 -> {outdir / f"{a.src}_icp域名.txt"}')

    seed = outdir / f'{a.src}_步骤④种子域名.txt'
    old = [l.strip() for l in seed.read_text(encoding='utf-8').splitlines() if l.strip()] if seed.exists() else []
    merged = sorted(set(old) | set(icp_domains))
    seed.write_text('\n'.join(merged) + '\n', encoding='utf-8')
    print(f'[③] ④种子合并: {len(old)} + {len(icp_domains)} -> {len(merged)} -> {seed}')


if __name__ == '__main__':
    main()
