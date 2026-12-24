# -*- coding: utf-8 -*-
"""
全域档·子域名爆破: OneForAll 包装器
流程: ③根域名种子 -> OneForAll全渠道枚举(被动聚合+爆破+解析) -> 结果CSV
      -> 根域名白名单归属过滤(边界保护) -> 与④已有主机名对比标新 -> 输出xlsx/csv
用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/全域档/oneforall_run.py --src 某省级运营商
  py -X utf8 ... --src 某物流集团 [--seeds 自备种子.txt] [--oneforall-dir 工具/OneForAll]
依赖: OneForAll已安装(pip install -r requirements.txt), 耗时~3-10分钟/域名
"""
import argparse, csv, io, json, os, re, subprocess, sys
from pathlib import Path

import openpyxl
from openpyxl.styles import Font, PatternFill

ROOT = Path.cwd()
DEFAULT_OFA = ROOT / '工具' / 'OneForAll'

def _write_cfg(cfgp, new_text):
    """原子写配置: 先写临时文件再替换, 避免截断损坏(setting.py曾被open('w')截断清空)"""
    tmp = str(cfgp) + '.tmp'
    io.open(tmp, 'w', encoding='utf-8').write(new_text)
    os.replace(tmp, str(cfgp))


def _restore_cfg(cfgp):
    """把 brute_wordlist_path 还原为 None(OneForAll默认 subnames.txt)"""
    try:
        t = io.open(cfgp, encoding='utf-8').read()
        _write_cfg(cfgp, re.sub(r"brute_wordlist_path\s*=\s*r?'[^']*'",
                                lambda m: 'brute_wordlist_path = None', t))
    except Exception:
        pass


def reg_root(d):
    """可注册根(近似): 取主域(处理常见二级后缀)"""
    parts = d.strip('.').split('.')
    if len(parts) >= 3 and parts[-2] in ('com', 'net', 'org', 'gov', 'edu', 'ac'):
        return '.'.join(parts[-3:])
    return '.'.join(parts[-2:])

def load_seeds(src, seeds_file):
    if seeds_file:
        return [l.strip() for l in io.open(seeds_file, encoding='utf-8') if l.strip()]
    f3 = ROOT / '步骤③输出' / f'{src}_备案资产清单.xlsx'
    wb = openpyxl.load_workbook(f3, read_only=True)
    ws = wb['根域名清单']
    seeds = []
    for r in ws.iter_rows(min_row=2, values_only=True):
        v = str(r[0] or '').strip()
        if re.fullmatch(r'[a-z0-9.-]+\.[a-z]{2,}', v, re.I):
            seeds.append(v.lower())
    return sorted(set(seeds))

def load_existing_hosts(src):
    """④已有主机名集合(标'新发现'用)"""
    f4 = ROOT / '步骤④输出' / f'{src}_Web资产URL.csv'
    hosts = set()
    if f4.exists():
        for r in csv.reader(io.open(f4, encoding='utf-8-sig')):
            for cell in r[:3]:
                m = re.search(r'([a-z0-9-]+(?:\.[a-z0-9-]+)+)', str(cell or ''), re.I)
                if m:
                    hosts.add(m.group(1).lower())
    return hosts

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--src', required=True)
    ap.add_argument('--seeds', default=None)
    ap.add_argument('--oneforall-dir', default=str(DEFAULT_OFA))
    ap.add_argument('--alive', default='True', help="OneForAll --alive 参数")
    ap.add_argument('--brute', default='True', help="是否启用爆破模块")
    ap.add_argument('--dict', default='default',
                    help="字典档位: default(95k)/medium(88万)/big/自定义路径; 混用逗号分隔如 medium,D:\\my.txt")
    a = ap.parse_args()

    ofa_dir = Path(a.oneforall_dir)
    if not (ofa_dir / 'oneforall.py').exists():
        print(f'[ERR] OneForAll未找到: {ofa_dir}')
        print('  安装: 下载 https://gh-proxy.com/https://github.com/shmilylty/OneForAll/archive/refs/heads/master.zip')
        print('        解压到 工具/OneForAll 并 pip install -r requirements.txt')
        sys.exit(1)

    seeds = load_seeds(a.src, a.seeds)
    print(f'[{a.src}] 种子 {len(seeds)} 个')

    # ============ 字典档位解析(灵活策略: 任务前由使用者选定, 支持混用) ============
    # 混用优先级: subnames.txt > subnames_medium.txt > subnames_big (用户定序, 自动排序)
    DICT_ALIAS = {'default': ofa_dir / 'data' / 'subnames.txt',
                  '95k': ofa_dir / 'data' / 'subnames.txt',
                  'medium': ofa_dir / 'data' / 'subnames_medium.txt',
                  'big': ofa_dir / 'data' / 'subnames_big.txt'}
    DICT_PRIORITY = {'default': 0, '95k': 0, 'medium': 1, 'big': 2}
    parts = [x.strip() for x in a.dict.split(',') if x.strip()]
    if len(parts) == 1 and parts[0].lower() == 'all':
        parts = ['default', 'medium', 'big']
    builtin = sorted([p_ for p_ in parts if p_.lower() in DICT_ALIAS],
                     key=lambda p_: DICT_PRIORITY[p_.lower()])
    custom = [p_ for p_ in parts if p_.lower() not in DICT_ALIAS]
    dict_files = [Path(DICT_ALIAS[p_]) for p_ in builtin] + [Path(p_) for p_ in custom]
    missing = [str(p_) for p_ in dict_files if not p_.exists()]
    if missing:
        print('[ERR] 字典不存在:', missing, ' (big档需先解压subnames_big.7z)')
        sys.exit(1)
    if len(dict_files) == 1:
        dict_used = dict_files[0]
    else:
        # 混用: 按优先级顺序合并去重(先入者保留位置, subnames.txt条目优先)
        dict_used = ofa_dir / 'data' / f'merged_{a.src}.txt'
        seen_l = set()
        with open(dict_used, 'w', encoding='utf-8') as out:
            for p_ in dict_files:
                for l in io.open(p_, encoding='utf-8', errors='ignore'):
                    l = l.strip()
                    if l and l not in seen_l:
                        seen_l.add(l)
                        out.write(l + '\n')
        print(f'混用字典(按优先级): {" > ".join(p_.name for p_ in dict_files)}')
    n_dict = sum(1 for _ in io.open(dict_used, encoding='utf-8', errors='ignore'))
    print(f'爆破字典: {dict_used.name} ({n_dict:,}条)')

    # 写入OneForAll配置(先算后写+原子替换; 运行结束还原为None)
    cfgp = ofa_dir / 'config' / 'setting.py'
    cfg_text = io.open(cfgp, encoding='utf-8').read()
    _write_cfg(cfgp, re.sub(r"brute_wordlist_path\s*=\s*r?'[^']*'",
                            lambda m: f"brute_wordlist_path = r'{dict_used.as_posix()}'",
                            cfg_text))
    if not seeds:
        _restore_cfg(cfgp)
        sys.exit(0)
    tf = ROOT / f'{a.src}_ofa_targets.txt'
    tf.write_text('\n'.join(seeds), encoding='utf-8')

    results_dir = ofa_dir / 'results'
    todo = []
    for s in seeds:
        out_csv = results_dir / f'{s}.csv'
        if not out_csv.exists():
            todo.append(s)
    if todo:
        print(f'调用 OneForAll 枚举 {len(todo)} 个种子(已有结果跳过)...')
        r = subprocess.run([sys.executable, '-X', 'utf8', str(ofa_dir / 'oneforall.py'),
                            '--targets', str(tf), '--alive', a.alive, 'run'],
                           cwd=str(ofa_dir), capture_output=True, text=True,
                           encoding='utf-8', errors='ignore')
        print(r.stdout[-1500:] if r.stdout else '')
        if r.returncode != 0:
            print('oneforall stderr:', (r.stderr or '')[-500:])
    # 还原OneForAll字典配置, 避免状态残留
    _restore_cfg(cfgp)

    exist_hosts = load_existing_hosts(a.src)

    # 泛解析预检: 随机前缀若能解析 => 该种子为泛解析域, 同IP结果降权
    # 兜底: DNS探测瞬时失败时, 用IP集中度(>=80%结果同IP且>=5条)推断
    import socket
    wildcard = {}
    seed_ips = {}
    for s in seeds:
        hit = 0
        for i in range(3):
            try:
                rand = f'w{os.getpid()}{i}rand{s}'
                socket.gethostbyname(rand)
                hit += 1
            except Exception:
                pass
        wildcard[s] = hit >= 1
        if wildcard[s]:
            print(f'  [泛解析] {s} 随机前缀可解析 -> 同IP结果将标"疑似泛解析"')
    # 先扫一遍各种子IP分布作兜底依据
    raw = {}
    for s in seeds:
        out_csv = results_dir / f'{s}.csv'
        ips = []
        if out_csv.exists():
            for rec in csv.DictReader(io.open(out_csv, encoding='utf-8-sig')):
                sub = (rec.get('subdomain') or '').strip().lower()
                ip = (rec.get('ip') or rec.get('resolve') or '').strip()
                if sub and ip and re.fullmatch(r'\d+\.\d+\.\d+\.\d+', ip):
                    ips.append(ip)
        raw[s] = ips
        if not wildcard.get(s) and len(ips) >= 5:
            from collections import Counter
            top, cnt = Counter(ips).most_common(1)[0]
            if cnt / len(ips) >= 0.8:
                wildcard[s] = True
                print(f'  [泛解析*] {s} {cnt}/{len(ips)}结果同IP {top} -> IP集中度推断')
    CERT_SRC = ('crtsh', 'certspotter', 'certinfo', 'cert')

    rows, kept, dropped = [], 0, 0
    seen = set()
    for s in seeds:
        out_csv = results_dir / f'{s}.csv'
        if not out_csv.exists():
            continue
        try:
            for rec in csv.DictReader(io.open(out_csv, encoding='utf-8-sig')):
                sub = (rec.get('subdomain') or rec.get('域名') or '').strip().lower()
                if not sub or sub in seen:
                    continue
                seen.add(sub)
                # 归属过滤: 子域必须落在种子自身后缀下
                ok = any(sub == s or sub.endswith('.' + s) for s in seeds)
                if not ok:
                    dropped += 1
                    continue
                kept += 1
                src = rec.get('source') or 'oneforall'
                conf = '高'
                if wildcard.get(s):
                    conf = '证书佐证' if any(c in src.lower() for c in CERT_SRC) else '疑似泛解析'
                rows.append({
                    '子域名': sub,
                    '解析IP': rec.get('ip') or rec.get('resolve') or '',
                    'CNAME': rec.get('cname') or '',
                    '端口': rec.get('port') or '',
                    '来源': src,
                    '所属种子': s,
                    '可信度': conf,
                    '是否新发现': '新' if sub not in exist_hosts else '',
                })
        except Exception as e:
            print(f'  解析 {out_csv.name} 失败: {e}')

    out_x = ROOT / '步骤④输出' / f'{a.src}_全域子域名.xlsx'
    os.makedirs(out_x.parent, exist_ok=True)
    wb = openpyxl.Workbook()
    ws = wb.active
    ws.title = '全域子域名'
    header = list(rows[0].keys()) if rows else \
        ['子域名', '解析IP', 'CNAME', '端口', '来源', '所属种子', '是否新发现']
    ws.append(header)
    for r_ in rows:
        ws.append([r_[k] for k in header])
    for cell in ws[1]:
        cell.font = Font(bold=True)
        cell.fill = PatternFill('solid', fgColor='DDEBF7')
    widths = [40, 18, 30, 10, 14, 26, 10]
    for i, w in enumerate(widths[:ws.max_column], 1):
        ws.column_dimensions[openpyxl.utils.get_column_letter(i)].width = w
    ws.freeze_panes = 'A2'
    wb.save(out_x)
    n_new = sum(1 for r_ in rows if r_['是否新发现'] == '新')
    print(f'完成: 子域 {kept} 个(白名单过滤剔除 {dropped}), 其中新发现 {n_new}')
    print(f'输出: {out_x}')
    print('后续: 新发现子域按④规则(存活/标题/归属)验证后并入资产池, 再交⑤指纹')

if __name__ == '__main__':
    main()
