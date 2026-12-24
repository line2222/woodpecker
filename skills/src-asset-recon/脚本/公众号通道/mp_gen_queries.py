# -*- coding: utf-8 -*-
"""
②单位清单 -> searchbiz查询词 (通用版, 自动识别两种风格)
- 分公司风格 (>50%单位以分公司结尾, 如运营商/银行): {区域}+品牌词 ({城市}移动)
- 公司名风格 (集团型, 如某物流集团): 剥后缀+剥城市前缀去重 (贵州某物流集团→某物流集团)
用法:
  py -X utf8 mp_gen_queries.py --src 某物流集团 [--brands 某物流集团,丰巢] [--out q.json]
  py -X utf8 mp_gen_queries.py --units 单位.xlsx [--suffix 移动] [--brands ..] [--out q.json]
输出: [{"q":"...","units":["全称",..]}]  供 mp_searchbiz.py batch 使用
"""
import sys, os, re, json, io, glob, argparse

CITIES = ['深圳', '北京', '上海', '广州', '杭州', '武汉', '成都', '重庆', '天津', '南京',
          '苏州', '西安', '长沙', '郑州', '青岛', '大连', '宁波', '厦门', '福州', '济南',
          '合肥', '南昌', '昆明', '贵阳', '兰州', '南宁', '石家庄', '太原', '沈阳', '长春',
          '哈尔滨', '海口', '银川', '西宁', '拉萨', '呼和浩特', '乌鲁木齐', '东莞', '佛山',
          '嘉兴', '无锡', '鄂州', '黄冈']
PROV = ['贵州', '湖南', '湖北', '广东', '江苏', '浙江', '山东', '河南', '河北', '四川',
        '福建', '云南', '陕西', '安徽', '江西', '辽宁', '吉林', '黑龙江', '广西', '海南',
        '甘肃', '青海', '台湾', '内蒙古', '宁夏', '新疆', '西藏']
SUFFIX = re.compile(r'(股份有限公司|有限责任公司|有限公司|（集团）|\(集团\)|集团公司)$')
BRANCH = re.compile(r'^(?P<parent>.{4,40}?公司)(?P<area>.{1,12}?)分公司$')

def load_units(path):
    units = []
    if path.endswith(('.xlsx', '.xlsm')):
        import openpyxl
        wb = openpyxl.load_workbook(path, read_only=True)
        # 优先找单位清单sheet(②输出或⑥大表里的②sheet), 否则第一个
        ws = None
        for s in wb.sheetnames:
            if '单位' in s or '②' in s:
                ws = wb[s]
                break
        if ws is None:
            ws = wb.worksheets[0]
        for r in ws.iter_rows(min_row=2, values_only=True):
            for c in r[:3]:
                if c and re.search(r'公司|银行|集团|中心|院$', str(c).strip()) and str(c).strip() not in units:
                    units.append(str(c).strip())
                    break
    else:
        for l in io.open(path, encoding='utf-8'):
            l = l.strip()
            if l:
                units.append(l)
    return units

def strip_city(s):
    for c in sorted(CITIES + PROV, key=len, reverse=True):
        if s.startswith(c) and len(s) - len(c) >= 3:
            s = s[len(c):]
            if s.startswith('市'):
                s = s[1:]
            break
    return s

def shorten(name):
    s = name.strip()
    for _ in range(3):
        s2 = SUFFIX.sub('', s)
        if s2 == s:
            break
        s = s2
    return s

def brand_core(units):
    """从第0层母公司名猜品牌词: 剥中国/集团/省份/有限公司后取前2字"""
    if not units:
        return None
    s = shorten(units[0])
    s = re.sub(r'^中国', '', s)
    s = re.sub(r'通信集团|集团', '', s)
    for p in PROV:
        s = s.replace(p, '')
    return s[:2] if len(s) >= 2 else None

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--src', default=None, help='按 {src}_单位名称清单 自动找②输出')
    ap.add_argument('--units', default=None, help='直接指定单位xlsx/txt')
    ap.add_argument('--suffix', default=None, help='分公司风格的品牌后缀(默认自动猜, 如 移动)')
    ap.add_argument('--brands', default='', help='额外品牌兜底词, 逗号分隔')
    ap.add_argument('--out', default=None)
    a = ap.parse_args()

    if not a.units and a.src:
        for pat in (r'步骤②输出\%s_单位名称清单.xlsx' % a.src.replace('\\', '\\\\'),
                    r'步骤②输出\%s_单位清单.txt' % a.src.replace('\\', '\\\\')):
            for p in glob.glob(os.path.join('.', pat)):
                a.units = p
                break
            if a.units:
                break
    if not a.units:
        print('需要 --src 或 --units')
        sys.exit(1)

    units = load_units(a.units)
    print('单位数:', len(units))

    n_branch = sum(1 for u in units if BRANCH.match(u))
    qmap = {}
    if n_branch / max(len(units), 1) > 0.5:
        core = a.suffix or brand_core(units)
        print(f'分公司风格 (brand_core={core})')
        parents = {BRANCH.match(u).group('parent') for u in units if BRANCH.match(u)}
        for u in units:
            m = BRANCH.match(u)
            if m:
                area = m.group('area')
                q = f'{area}{core}'
            else:
                q = shorten(u)
            if 2 <= len(q) <= 20:
                qmap.setdefault(q, [])
                qmap[q].append(u)
        for p in parents:
            sp = shorten(p)
            if 2 <= len(sp) <= 20:
                qmap.setdefault(sp, [])
                qmap[sp].append(p)
    else:
        print('公司名风格')
        for u in units:
            q = strip_city(shorten(u))
            if 2 <= len(q) <= 20:
                qmap.setdefault(q, [])
                qmap[q].append(u)

    for b in [x.strip() for x in a.brands.split(',') if x.strip()]:
        qmap.setdefault(b, [])

    out = a.out or re.sub(r'\.(xlsx|txt)$', '', os.path.basename(a.units)) + '_mp查询.json'
    data = [{'q': q, 'units': us} for q, us in qmap.items() if us] + \
           [{'q': q, 'units': []} for q, us in qmap.items() if not us]
    io.open(out, 'w', encoding='utf-8').write(json.dumps(data, ensure_ascii=False, indent=1))
    print('查询词数:', len(data), '->', out)

if __name__ == '__main__':
    main()
