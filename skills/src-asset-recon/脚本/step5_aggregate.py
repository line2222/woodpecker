# -*- coding: utf-8 -*-
"""step5_aggregate — 解析 TscanPlus JSON 结果 -> 每SRC指纹识别分表(子表⑤)"""
import json
import sys
from collections import Counter
from pathlib import Path

from openpyxl import Workbook
from openpyxl.styles import Alignment, Border, Font, PatternFill, Side
from openpyxl.utils import get_column_letter

WORK = Path.cwd() / '步骤⑤工作'
OUT = Path.cwd() / '步骤⑤输出'
OUT.mkdir(exist_ok=True)

HDR_FILL = PatternFill('solid', fgColor='1A4D8F')
HDR_FONT = Font(name='微软雅黑', size=10, bold=True, color='FFFFFF')
BODY = Font(name='微软雅黑', size=9)
ALT = PatternFill('solid', fgColor='F2F6FC')
RED = PatternFill('solid', fgColor='FDECEA')
THIN = Side(style='thin', color='D9D9D9')
BORDER = Border(left=THIN, right=THIN, top=THIN, bottom=THIN)


def sheet(ws, headers, rows, widths):
    ws.append(headers)
    for c in range(1, len(headers) + 1):
        cell = ws.cell(row=1, column=c)
        cell.fill, cell.font, cell.border = HDR_FILL, HDR_FONT, BORDER
        cell.alignment = Alignment(horizontal='center', vertical='center')
    for r, row in enumerate(rows, start=2):
        for c, v in enumerate(row, start=1):
            cell = ws.cell(row=r, column=c, value=v)
            cell.font, cell.border = BODY, BORDER
            cell.alignment = Alignment(vertical='center')
            if r % 2 == 0:
                cell.fill = ALT
    for i, w in enumerate(widths, start=1):
        ws.column_dimensions[get_column_letter(i)].width = w
    ws.freeze_panes = 'A2'
    ws.auto_filter.ref = f'A1:{get_column_letter(len(headers))}{len(rows) + 1}'


def server_of(rec):
    for line in (rec.get('response') or '').splitlines():
        if line.lower().startswith('server:'):
            return line.split(':', 1)[1].strip()
    return ''


ALL = [('某混合型SRC', 'KY'), ('某安全厂商', 'AH'), ('某电商SaaS', 'YZ')]  # 历史示例, 可继续追加
# 用法: py step5_aggregate.py 某电商SaaS=YZ,某物流集团=SF   (名称=块前缀; 不带=则取ALL中已有项)
urls_file = ''
args = sys.argv[1:]
if '--urls' in args:
    i = args.index('--urls')
    urls_file = args[i + 1] if i + 1 < len(args) else ''
    args = args[:i] + args[i + 2:]
WHITELIST = None
if urls_file:
    from pathlib import Path as _P
    WHITELIST = {u.strip().rstrip('/') for u in _P(urls_file).read_text(encoding='utf-8').splitlines() if u.strip()}
    print(f'[白名单] {len(WHITELIST)} 条输入URL(TscanPlus输出含历史会话累积, 只保留本次目标)')
pairs = []
for arg in (args[0].split(',') if args else [s for s, _ in ALL]):
    if '=' in arg:
        s, p = arg.split('=', 1)
        pairs.append((s, p))
    else:
        pairs.extend([(s, p) for s, p in ALL if s == arg] or [(arg, arg.upper()[:2])])
for src, prefix in pairs:
    recs = []
    for f in sorted((WORK / 'out').glob(f'{prefix}_*.json')):
        try:
            d = json.loads(f.read_text(encoding='utf-8'))
        except Exception:
            continue
        for sec in d.get('sections', []):
            if sec.get('name') == 'UrlScan':
                recs += sec.get('data') or []
    seen = set()
    rows = []
    for r in recs:
        t = r.get('target')
        if not t or t in seen:
            continue
        if WHITELIST is not None and t.strip().rstrip('/') not in WHITELIST:
            continue
        seen.add(t)
        rows.append([t, r.get('code', ''), r.get('title') or '', server_of(r),
                     r.get('mid') or r.get('banner') or '', r.get('banner') or '',
                     r.get('os') or '', r.get('len_body', ''), r.get('area') or ''])
    rows.sort(key=lambda x: (str(x[4]) == '', x[4], x[0]))

    wb = Workbook()
    ws = wb.active
    ws.title = '指纹识别结果'
    sheet(ws, ['URL', '状态码', '标题', 'Server', '指纹(mid)', 'Banner', 'OS', '响应长度', '地区'],
          rows, [58, 7, 30, 18, 20, 16, 10, 9, 10])
    for row_idx in range(2, len(rows) + 2):
        if not rows[row_idx - 2][4] or str(rows[row_idx - 2][4]).lower() == 'none':
            for c in range(1, 10):
                ws.cell(row=row_idx, column=c).fill = RED

    st = wb.create_sheet('汇总')
    def fp(v): return '未识别' if (not v or str(v).lower() == 'none') else v
    finger_counter = Counter(fp(r[4]) for r in rows)
    code_counter = Counter(str(r[1]) for r in rows)
    n_f = sum(1 for r in rows if r[4] and str(r[4]).lower() != 'none')
    info = [
        ('SRC', f'{src}（步骤⑤ 指纹识别）'),
        ('扫描URL数', len(rows)),
        ('识别出指纹', f'{n_f} ({n_f * 100 // max(len(rows), 1)}%)'),
        ('工具', 'TscanPlus v3.5.0 官方CLI · -m url · -finger tiny · -wt 10 · 块间20s低频'),
        ('', ''),
        ('指纹分布 TOP15', ''),
    ]
    for i, (k, v) in enumerate(finger_counter.most_common(15), start=len(info) + 1):
        info.append((f'  {k}', v))
    info += [('', ''), ('状态码分布', '')]
    for i, (k, v) in enumerate(sorted(code_counter.items()), start=len(info) + 1):
        info.append((f'  {k}', v))
    st['A1'] = f'{src}SRC 步骤⑤ 指纹识别汇总'
    st['A1'].font = Font(name='微软雅黑', size=12, bold=True)
    for i, (k, v) in enumerate(info, start=3):
        st.cell(row=i, column=1, value=k).font = Font(name='微软雅黑', size=10, bold=True)
        st.cell(row=i, column=2, value=v).font = BODY
    st.column_dimensions['A'].width = 34
    st.column_dimensions['B'].width = 60
    wb.save(OUT / f'{src}_指纹识别结果.xlsx')
    print(f'{src}: {len(rows)}条URL, 指纹识别{n_f}条 -> {OUT / f"{src}_指纹识别结果.xlsx"}')
    print('  TOP指纹:', finger_counter.most_common(8))
