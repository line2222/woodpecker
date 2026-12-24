# -*- coding: utf-8 -*-
"""fofa_full_sweep — 全量补扫(FOFA版): 翻页至库中总数, F点底线保护, 断点累积

由 quake_full_sweep.py 移植(2026-11, Quake→FOFA):
  - 认证: 工作区根目录 fofa_key.txt(一行 `邮箱:Key`) 或环境变量 FOFA_EMAIL/FOFA_KEY
  - 接口: GET https://fofa.info/api/v1/search/all (qbase64) ; 余额 GET /api/v1/info/my(免费)
  - 语法映射: domain="x" / ip="x" / icp="x" / after="YYYY-MM-DD"
    (★不要用 protocol= 过滤: 它与 domain= 组合几乎不交集, 实测大型域域名条件 8318→5;
     web 资产由客户端按返回的 protocol 字段是否 http/https 过滤)
  - 响应 size 字段 = 该查询库中总条数(免费获取, 对应 Quake pagination.total)
  - 限频: [45012]/HTTP429 "请求速度过快" → 自动退避 6s×n (对应 Quake q3005)
  - 计费: 按返回行扣F点/额度; FLOOR 底线保护 + "余额不足/401"立即停

用法(工作区根目录): py -X utf8 SRC资产收集工具包/脚本/fofa_full_sweep.py --src <名称>[,名称2]
"""
import argparse
import base64
import csv
import json
import os
import time
from datetime import date, timedelta
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import quote
from urllib.request import Request, urlopen

BASE = Path.cwd()  # 必须在工作区根目录下运行
API = 'https://fofa.info/api/v1'
SEED = BASE / '步骤③输出'
OUT = BASE / '步骤④输出'
FIELDS = 'ip,port,host,domain,protocol,link,status_code,title,server,org,asn,city,icp'
IDX = {f: i for i, f in enumerate(FIELDS.split(','))}
FLOOR = 100           # F点(fofa_point+免费F点)底线, 低于即停; --floor 可调
RATE = 1.2            # 常规请求间隔秒; 429/[45012] 时自动退避6s×n
MAXQ = 10000          # 单查询默认翻页上限(FOFA单查询最大返回1万条)
SAAS = {'saaswaf.com', 'secvendor-waf.cn', 'websaas.cn', 'websaas.com.cn'}
AH_ICP = []            # 占位：填入目标 ICP 备案号，如 ['京ICP备xxxxxxxx号']
BLACK_HOSTS = []       # 占位：填入需要排除的 host 后缀，如 ['host.example.com']
CDN_KEYWORDS = ['cloudflare', 'akamai', 'fastly', 'cloudfront', 'cdnetworks',
                'limelight', 'edgio', '网宿', 'wangsu', 'cdn']
VALID_STATUS = {200, 201, 204, 206, 301, 302, 303, 307, 308, 400, 401, 403, 405, 500}
# 命中即全局停止的错误关键词(认证失效/余额不足)
STOP_WORDS = ('余额不足', '免费额度', '401', 'unauthorized', 'apikey', 'api key')


def load_key():
    f = BASE / 'fofa_key.txt'
    if f.exists():
        parts = [p for p in f.read_text(encoding='utf-8').split() if p]
        if len(parts) == 1 and ':' in parts[0]:
            e, k = parts[0].split(':', 1)
            return e.strip(), k.strip()
        if len(parts) >= 2:
            return parts[0].strip(), parts[1].strip()
        raise SystemExit('[凭证] fofa_key.txt 格式应为: 一行 `邮箱:Key`')
    e, k = os.environ.get('FOFA_EMAIL', '').strip(), os.environ.get('FOFA_KEY', '').strip()
    if e and k:
        return e, k
    raise SystemExit('[凭证] 缺 fofa_key.txt(工作区根目录, 一行 `邮箱:Key`) 或环境变量 FOFA_EMAIL/FOFA_KEY')


EMAIL, KEY = load_key()


def api(path, params):
    qs = '&'.join(f'{k}={quote(str(v), safe="")}' for k, v in params.items())
    req = Request(f'{API}{path}?{qs}', method='GET')
    try:
        with urlopen(req, timeout=40) as r:
            return json.loads(r.read().decode())
    except HTTPError as e:
        try:
            return json.loads(e.read().decode())
        except Exception:
            return {'error': True, 'errmsg': f'HTTP {e.code}'}
    except Exception as e:
        return {'error': True, 'errmsg': f'network: {type(e).__name__}'}


def retryable(msg):
    m = str(msg or '').lower()
    return '45012' in m or '429' in m or '过快' in m or m.startswith('network')


def search(q, size=100, page=1):
    qb = base64.urlsafe_b64encode(q.encode()).decode()
    r = None
    for i in range(4):
        r = api('/search/all', {'email': EMAIL, 'key': KEY, 'qbase64': qb,
                                'size': size, 'page': page, 'full': 'false',
                                'fields': FIELDS})
        if not r.get('error'):
            return r
        if retryable(r.get('errmsg')):
            time.sleep(6 * (i + 1))
            continue
        return r
    return r


def points():
    """F点余额(fofa_point+remain_free_point); 字段缺失返回None(跳过底线保护)"""
    r = api('/info/my', {'email': EMAIL, 'key': KEY})
    if r.get('error'):
        return None
    fp, rfp = r.get('fofa_point'), r.get('remain_free_point')
    if fp is None and rfp is None:
        return None
    return int(fp or 0) + int(rfp or 0)


def strip_host(h):
    h = str(h or '').strip().lower()
    for p in ('https://', 'http://'):
        if h.startswith(p):
            h = h[len(p):]
    return h.split('/')[0].split(':')[0]


def to_int(s):
    try:
        return int(str(s).split(',')[0].strip())
    except Exception:
        return None


def to_row(vals):
    g = lambda f: (vals[IDX[f]] if IDX[f] < len(vals) else '') or ''
    ip, port = g('ip'), str(g('port'))
    # FOFA: host=完整主机名(可能带scheme/端口), domain=根域名 —— hostname优先(④B/④D比对靠它)
    host = strip_host(g('host')) or g('domain') or ip
    proto, link = g('protocol'), g('link')
    scheme = proto.split('(')[-1].rstrip(')') if '(' in proto else proto  # kubernetes(https)→https
    if link:
        url = link
    else:
        default = (scheme == 'https' and port == '443') or (scheme == 'http' and port == '80')
        url = f'{scheme}://{host}' + ('' if default or not port else f':{port}')
    return {'url': url, 'host': host, 'ip': ip, 'port': port,
            'status': to_int(g('status_code')), 'title': str(g('title'))[:60],
            'service': proto or '', 'org': g('org'), 'asn': str(g('asn')),
            'city': g('city'), 'icp': g('icp')}


def bad(r):
    # FOFA差异: protocol 查询字段与 domain= 组合几乎不交集(实测大型域: domain 8318→domain+protocol 5),
    # 故查询不带协议条件, 改为客户端按返回的 protocol 字段过滤 web 资产
    if (r['service'] or '').lower() not in ('http', 'https'):
        return 'non_web'
    # FOFA差异: status_code 常为 0/空(未探测, 实测baidu/163等100%为0) → 视为未知保留, 存活由⑤复核
    # 仅剔除"已确认无效"的状态码(404/502/503等不在白名单的)
    if r['status'] not in (None, 0) and r['status'] not in VALID_STATUS:
        return 'invalid_status'
    if any((r['host'] or '').endswith(b) for b in BLACK_HOSTS):
        return 'blacklist'
    org = (str(r['org']) + str(r['asn'])).lower()
    if any(k in org for k in CDN_KEYWORDS):
        return 'cdn'
    return None


def load_existing(src):
    f = OUT / f'{src}_Web资产URL.json'
    rows, seen = [], set()
    if f.exists():
        rows = json.loads(f.read_text(encoding='utf-8'))
        seen = {r['url'] for r in rows}
    return rows, seen


def save(src, rows):
    (OUT / f'{src}_Web资产URL.json').write_text(
        json.dumps(rows, ensure_ascii=False, indent=1), encoding='utf-8')
    with open(OUT / f'{src}_Web资产URL.csv', 'w', encoding='utf-8-sig', newline='') as f:
        w = csv.writer(f)
        w.writerow(['URL', '主机名', 'IP', '端口', '状态码', '标题', '服务', '所属单位(ORG)', '城市', 'ICP备案号'])
        for r in rows:
            w.writerow([r['url'], r['host'], r['ip'], r['port'], r['status'],
                        r['title'], r['service'], r['org'], r['city'], r['icp']])


def chunks(items, n=20):
    return [items[i:i + n] for i in range(0, len(items), n)]


def build_queries(src, after):
    d = [l for l in (SEED / f'{src}_步骤④种子域名.txt').read_text(encoding='utf-8').splitlines() if l]
    ips = [x for x in d if x.replace('.', '').isdigit()]
    doms = [x for x in d if x not in ips]
    prio = {}  # 占位：可填 {任务名: [优先域名, ...]}，把重点域名排到查询前面
    doms = prio.get(src, []) + [x for x in doms if x not in prio.get(src, [])]
    tclip = f' && after="{after}"' if after else ''
    qs = []
    if src == '某安全厂商':
        normal = [x for x in doms if x not in SAAS]
        for c in chunks(normal):
            qs.append(('域名', '(' + ' || '.join(f'domain="{x}"' for x in c) + ')' + tclip))
        icq = ' || '.join(f'icp="{x}"' for x in AH_ICP)
        for d_ in sorted(SAAS):
            qs.append((f'SaaS·{d_}', f'domain="{d_}"' + tclip + f' && ({icq})'))
    else:
        for c in chunks(doms):
            qs.append(('域名', '(' + ' || '.join(f'domain="{x}"' for x in c) + ')' + tclip))
    for c in chunks(ips):
        qs.append(('IP', '(' + ' || '.join(f'ip="{x}"' for x in c) + ')' + tclip))
    return qs


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--src', default='某物流集团,某混合型SRC,某安全厂商', help='要跑的SRC, 逗号分隔')
    ap.add_argument('--floor', type=int, default=FLOOR, help='F点底线, 低于即停')
    ap.add_argument('--after', default='auto', help='数据时间下限 YYYY-MM-DD; auto=今天-183天; none=不限')
    ap.add_argument('--size', type=int, default=100, help='每页行数')
    ap.add_argument('--max', dest='maxq', type=int, default=MAXQ, help='单查询翻页行数上限')
    ap.add_argument('--rate', type=float, default=RATE, help='常规请求间隔秒')
    a = ap.parse_args()
    if a.after.lower() in ('none', '0', 'no', ''):
        after = ''
    elif a.after.lower() == 'auto':
        after = (date.today() - timedelta(days=183)).isoformat()
    else:
        after = a.after

    KNOWN = ['某物流集团', '某混合型SRC', '某安全厂商', '某电商SaaS']
    srcs = [s.strip() for s in a.src.split(',') if s.strip()]
    order = [s for s in KNOWN if s in srcs] + [s for s in srcs if s not in KNOWN]
    OUT.mkdir(exist_ok=True)
    start_pts = points()
    if start_pts is None:
        print('[F点] 余额字段不可读, 跳过底线保护(仍会在 余额不足/401 错误时停)')
    else:
        print(f'[F点] 起点 {start_pts}', flush=True)
    spend = 0     # 行数(参考)
    fspend = 0    # 实际F点消耗(响应 consumed_fpoint 累计; 不用行数估算)
    for src in order:
        rows, seen = load_existing(src)
        dropped = {}
        print(f'\n===== {src}: 已有{len(rows)}条 =====', flush=True)
        for label, q in build_queries(src, after):
            page, got = 1, 0
            while True:
                if start_pts is not None and (start_pts - fspend) <= a.floor:
                    print(f'  [F点底线] 剩余估算{start_pts - fspend}, 停止', flush=True)
                    save(src, rows)
                    return
                r = search(q, a.size, page)
                if r.get('error'):
                    msg = str(r.get('errmsg'))
                    if any(w in msg.lower() for w in STOP_WORDS):
                        print(f'  [停止] {msg[:80]}', flush=True)
                        save(src, rows)
                        return
                    break
                data = r.get('results') or []
                got += len(data)
                spend += len(data)
                fspend += int(r.get('consumed_fpoint') or 0)
                for it in data:
                    row = to_row(it)
                    k = row['url']   # 按URL去重: FOFA同ip:port常挂多主机名(vhost), ip:port去重会丢资产
                    if k in seen:
                        continue
                    seen.add(k)
                    w = bad(row)
                    if w:
                        dropped[w] = dropped.get(w, 0) + 1
                        continue
                    rows.append(row)
                total = int(r.get('size') or 0)
                page += 1
                if len(data) < a.size or got >= min(total, a.maxq):
                    print(f'  [{label}] 累计取{got}(库总{total}) -> 有效{len(rows)} '
                          f'剔除{sum(dropped.values())} 行{spend} F点{fspend}', flush=True)
                    break
                time.sleep(a.rate)
            save(src, rows)   # 标签级断点落盘
            time.sleep(a.rate)
        save(src, rows)
        print(f'  => {src} 保存: {len(rows)}条', flush=True)
        now = points()   # 校准(以实际余额差为准)
        if start_pts is not None and now is not None:
            fspend = max(fspend, start_pts - now)
    final = points()
    print(f'\n[完成] 最终剩余F点 {final}' if final is not None else '\n[完成]', flush=True)


if __name__ == '__main__':
    main()
