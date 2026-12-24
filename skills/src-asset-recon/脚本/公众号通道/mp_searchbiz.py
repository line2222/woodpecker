# -*- coding: utf-8 -*-
"""
公众号通道·searchbiz API版 (纯HTTP, 零桌面干扰)
原理: 公众平台(mp.weixin.qq.com)后台的公众号搜索接口, 需一个公众号运营号登录态
      (个人订阅号即可)。登录一次抓Cookie+token, 之后批量查询全走HTTP。

用法:
  1) 登录态捕获二选一:
     a. 扫码: py -X utf8 mp_searchbiz.py login
        -> 弹出Playwright窗口显示二维码, 手机公众号后台扫码确认
     b. 已在Firefox登录过后台: py -X utf8 mp_searchbiz.py ff-cookie <token>
        (token=登录后URL里的 token=xxxx; Firefox cookies.sqlite为明文可直接提取)
     -> 均保存 mp_session.json (cookies + token, 属敏感凭证, 勿入工具包)
  2) 批量查询:
     py -X utf8 mp_searchbiz.py batch wx_queries.json --out mp_searchbiz.jsonl
     (断点续跑; 返回ret!=0自动停车提示重新登录)

依赖: pip install playwright requests  (playwright install chromium 已装则跳过)
实测: 某省级运营商110单位 12分钟 110/110成功0错误; 市公司级账号全部首位命中
"""
import sys, os, re, json, time, random, io, argparse, glob, shutil, sqlite3, tempfile

import requests

BASE = os.path.dirname(os.path.abspath(__file__))
SESSION_FILE = os.path.join(BASE, 'mp_session.json')
UA = ('Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 '
      '(KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36')

# ---------------- 登录态捕获 ----------------
def cmd_login():
    from playwright.sync_api import sync_playwright
    with sync_playwright() as p:
        browser = p.chromium.launch(headless=False)
        ctx = browser.new_context(user_agent=UA)
        page = ctx.new_page()
        page.goto('https://mp.weixin.qq.com/')
        print('请在弹出的窗口中用手机公众号后台扫码登录...')
        # 等待登录成功: URL带token
        for _ in range(120):  # 最长4分钟
            time.sleep(2)
            url = page.url
            m = re.search(r'token=(\d+)', url)
            if m and '/cgi-bin/' in url or m and 'home' in url:
                break
            try:
                m2 = re.search(r'token["\']?\s*[:=]\s*(\d+)', page.content())
                if m2:
                    m = m2
                    break
            except Exception:
                pass
        m = re.search(r'token=(\d+)', page.url) or re.search(r'token["\']?\s*[:=]\s*(\d+)', page.content())
        if not m:
            print('未捕获到token, 登录超时/失败')
            browser.close()
            return
        token = m.group(1)
        cookies = ctx.cookies()
        data = {'token': token, 'cookies': {c['name']: c['value'] for c in cookies
                                            if 'weixin' in c['domain'] or 'qq.com' in c['domain']}}
        io.open(SESSION_FILE, 'w', encoding='utf-8').write(json.dumps(data, ensure_ascii=False, indent=1))
        print(f'已保存登录态: {SESSION_FILE} (token={token}, cookies={len(data["cookies"])})')
        browser.close()

# ---------------- Firefox Cookie提取 ----------------
def cmd_ff_cookie(token):
    """从运行中的Firefox提取mp.weixin.qq.com登录态(用户已在自己浏览器登录)"""
    profiles = glob.glob(os.path.expandvars(r'%APPDATA%\Mozilla\Firefox\Profiles\*'))
    best = {}
    for prof in profiles:
        src = os.path.join(prof, 'cookies.sqlite')
        if not os.path.exists(src):
            continue
        tmp = os.path.join(tempfile.gettempdir(), 'ff_cookies_copy.sqlite')
        try:
            shutil.copy2(src, tmp)
            wal = src + '-wal'
            if os.path.exists(wal):
                shutil.copy2(wal, tmp + '-wal')
            con = sqlite3.connect(tmp)
            rows = con.execute(
                "SELECT host, name, value FROM moz_cookies "
                "WHERE host LIKE '%qq.com' OR host LIKE '%weixin%'").fetchall()
            con.close()
        except Exception:
            continue
        cur = {n: v for h, n, v in rows if 'sid' in n.lower() or 'slave' in n.lower()
               or n in ('wxuin', 'mm_lang', 'data_bizuin', 'data_ticket')}
        if len(cur) > len(best):
            best = cur
    if not best:
        print('未找到公众平台会话Cookie (Firefox是否已登录mp.weixin.qq.com?)')
        return
    data = {'token': token, 'cookies': best}
    io.open(SESSION_FILE, 'w', encoding='utf-8').write(json.dumps(data, ensure_ascii=False, indent=1))
    print(f'已保存登录态 {SESSION_FILE} (token={token}, cookies={len(best)})')

# ---------------- 批量查询 ----------------
def load_session():
    d = json.load(io.open(SESSION_FILE, encoding='utf-8'))
    s = requests.Session()
    s.headers.update({'User-Agent': UA, 'Referer': 'https://mp.weixin.qq.com/cgi-bin/home?t=home'
                      + f'&lang=zh_CN&token={d["token"]}'})
    for k, v in d['cookies'].items():
        s.cookies.set(k, v, domain='.qq.com')
    return s, d['token']

def searchbiz(s, token, query, count=5):
    url = 'https://mp.weixin.qq.com/cgi-bin/searchbiz'
    params = {'action': 'search_biz', 'token': token, 'lang': 'zh_CN', 'f': 'json',
              'ajax': 1, 'random': round(random.random(), 17), 'query': query,
              'begin': 0, 'count': count}
    r = s.get(url, params=params, timeout=15)
    r.raise_for_status()
    return r.json()

def cmd_batch(qfile, out, delay=(4, 8)):
    raw = io.open(qfile, encoding='utf-8').read().strip()
    if raw.startswith('['):
        queries = [d['q'] if isinstance(d, dict) else d for d in json.loads(raw)]
    else:
        queries = [l.strip() for l in raw.splitlines() if l.strip()]
    done = set()
    if os.path.exists(out):
        for line in io.open(out, encoding='utf-8'):
            try:
                d = json.loads(line)
                if d.get('list') or d.get('total') == 0:
                    done.add(d['query'])
            except Exception:
                pass
    s, token = load_session()
    ok = err = 0
    for i, q in enumerate(queries):
        if q in done:
            continue
        try:
            j = searchbiz(s, token, q)
            rec = {'query': q, 'ts': time.strftime('%H:%M:%S')}
            if j.get('base_resp', {}).get('ret') == 0:
                rec.update({'total': j.get('total', 0),
                            'list': [{'nickname': x.get('nickname'),
                                      'alias': x.get('alias'),
                                      'service_type': x.get('service_type'),
                                      'verified': x.get('verified'),
                                      'raw': x if i == 0 else None}
                                     for i, x in enumerate(j.get('list') or [])]})
                tag = 'OK'
                ok += 1
            else:
                rec['err'] = j.get('base_resp', {})
                tag = 'API_ERR'
                err += 1
        except Exception as e:
            rec = {'query': q, 'err': str(e)[:120]}
            tag = 'EXC'
            err += 1
        with io.open(out, 'a', encoding='utf-8') as f:
            f.write(json.dumps(rec, ensure_ascii=False) + '\n')
        names = [x.get('nickname') for x in rec.get('list') or []][:5]
        print(f'[{i+1}/{len(queries)}] {tag} {q} total={rec.get("total")} {names}', flush=True)
        if tag == 'API_ERR':
            print('登录态可能失效/触发风控, 停止; 重新 login 后续跑', flush=True)
            break
        time.sleep(random.uniform(*delay))
    print(f'DONE ok={ok} err={err}')

if __name__ == '__main__':
    if len(sys.argv) > 1 and sys.argv[1] == 'login':
        cmd_login()
    elif len(sys.argv) > 2 and sys.argv[1] == 'ff-cookie':
        cmd_ff_cookie(sys.argv[2])
    elif len(sys.argv) > 2 and sys.argv[1] == 'batch':
        qfile = sys.argv[2]
        out = os.path.join(BASE, 'mp_searchbiz.jsonl')
        for idx, t in enumerate(sys.argv):
            if t == '--out' and idx + 1 < len(sys.argv):
                out = sys.argv[idx + 1]
            elif t.startswith('--out='):
                out = t[6:]
        cmd_batch(qfile, out)
    else:
        print('用法: mp_searchbiz.py login | ff-cookie <token> | batch <queries> [--out x.jsonl]')
