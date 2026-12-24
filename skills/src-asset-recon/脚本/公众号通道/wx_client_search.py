# -*- coding: utf-8 -*-
"""
微信PC客户端 公众号直搜 (工具包通用版)
原理: 微信主窗口搜索框粘贴单位短名 -> 回车 -> 搜一搜窗口(WeChatAppEx)整页加载
      -> UIA树直读账号卡片(账号名+类型+认证主体) -> 认证主体==单位全称即归属确认
依赖: pip install pywin32 uiautomation comtypes Pillow
前提: 微信PC客户端已登录(建议小号); 桌面可用(后台跑会与用户抢焦点, 建议空闲时跑)

用法:
  py -X utf8 wx_client_search.py --queries q.json --out result.jsonl \
      --entity-prefix "XX集团YY省有限公司" [--shots shots] [--units xlsx]
  q.json: [{"q":"{城市}移动","unit":"XX集团YY省有限公司丹东分公司"}, ...]
输出: jsonl 每行 {q, unit, ts, entities, accounts, misc, png, error}
      entities 命中 --entity-prefix 的公司主体全称 -> 归属判定依据
"""
import sys, os, re, json, time, random, argparse, ctypes
import win32gui, win32ui, win32con, win32api, win32process, win32clipboard
from PIL import Image

ACC_RE = re.compile(r'^([\u4e00-\u9fa5A-Za-z0-9·]{2,16}?)(?:微信)?公众号$')
user32 = ctypes.windll.user32

# ---------- 进程/窗口发现 ----------
def find_pids_by_names(names):
    """CreateToolhelp32Snapshot 按进程名找pid"""
    import struct
    TH32CS_SNAPPROCESS = 2
    class PROCESSENTRY32W(ctypes.Structure):
        _fields_ = [('dwSize', ctypes.c_uint), ('cntUsage', ctypes.c_uint),
                    ('th32ProcessID', ctypes.c_uint),
                    ('th32DefaultHeapID', ctypes.POINTER(ctypes.c_ulong)),
                    ('th32ModuleID', ctypes.c_uint), ('cntThreads', ctypes.c_uint),
                    ('th32ParentProcessID', ctypes.c_uint), ('pcPriClassBase', ctypes.c_int),
                    ('dwFlags', ctypes.c_uint), ('szExeFile', ctypes.c_wchar * 260)]
    snap = ctypes.windll.kernel32.CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0)
    pe = PROCESSENTRY32W(); pe.dwSize = ctypes.sizeof(PROCESSENTRY32W)
    out = {}
    ok = ctypes.windll.kernel32.Process32FirstW(snap, ctypes.byref(pe))
    while ok:
        exe = pe.szExeFile
        for n in names:
            if exe.lower() == n.lower() and n not in out:
                out[n] = pe.th32ProcessID
        ok = ctypes.windll.kernel32.Process32NextW(snap, ctypes.byref(pe))
    ctypes.windll.kernel32.CloseHandle(snap)
    return out

def windows_of(pid):
    out = []
    def cb(h, _):
        if not win32gui.IsWindowVisible(h):
            return
        _, p = win32process.GetWindowThreadProcessId(h)
        if p == pid and win32gui.GetWindowText(h):
            l, t, r, b = win32gui.GetWindowRect(h)
            if (r - l) > 600 and (b - t) > 400:
                out.append((h, l, t, r, b))
    win32gui.EnumWindows(cb, None)
    return out

# ---------- 输入/截图原语 ----------
def force_foreground(h):
    if win32gui.IsIconic(h):
        win32gui.ShowWindow(h, 9); time.sleep(0.4)
    fg = win32gui.GetForegroundWindow()
    me = win32api.GetCurrentThreadId()
    ft, _ = win32process.GetWindowThreadProcessId(fg)
    tt, _ = win32process.GetWindowThreadProcessId(h)
    if fg != h:
        user32.AttachThreadInput(me, ft, True); user32.AttachThreadInput(me, tt, True)
        try:
            win32gui.BringWindowToTop(h); win32gui.SetForegroundWindow(h)
        except Exception:
            pass
        user32.AttachThreadInput(me, tt, False); user32.AttachThreadInput(me, ft, False)
    time.sleep(0.35)
    return win32gui.GetForegroundWindow() == h

def click(x, y):
    win32api.SetCursorPos((int(x), int(y))); time.sleep(0.15)
    win32api.mouse_event(2, 0, 0, 0, 0); time.sleep(0.06)
    win32api.mouse_event(4, 0, 0, 0, 0)

def key(vk, up=False):
    win32api.keybd_event(vk, 0, 2 if up else 0, 0)

def paste_text(s):
    for _ in range(4):
        try:
            win32clipboard.OpenClipboard()
            win32clipboard.EmptyClipboard()
            win32clipboard.SetClipboardData(13, s)
            win32clipboard.CloseClipboard()
            return True
        except Exception:
            time.sleep(0.25)
    return False

def ctrl_v():
    key(0x11); key(0x56); key(0x56, True); key(0x11, True)

def capture(hwnd, path):
    l, t, r, b = win32gui.GetWindowRect(hwnd)
    w, h = r - l, b - t
    hdc = win32gui.GetWindowDC(hwnd)
    mfc = win32ui.CreateDCFromHandle(hdc)
    save = mfc.CreateCompatibleDC()
    bmp = win32ui.CreateBitmap()
    bmp.CreateCompatibleBitmap(mfc, w, h)
    save.SelectObject(bmp)
    user32.PrintWindow(hwnd, save.GetSafeHdc(), 2)  # PW_RENDERFULLCONTENT
    tmp = path + '.bmp'
    bmp.SaveBitmapFile(save, tmp)
    win32gui.DeleteObject(bmp.GetHandle())
    save.DeleteDC(); mfc.DeleteDC()
    win32gui.ReleaseDC(hwnd, hdc)
    Image.open(tmp).save(path); os.remove(tmp)
    return w, h

# ---------- UIA读取 ----------
def read_uia(hwnd, ent_prefix, max_el=900):
    import uiautomation as auto
    ent_re = re.compile(re.escape(ent_prefix) + r'[\u4e00-\u9fa5]{0,6}分公司')
    entities, accounts, misc = [], [], []
    try:
        win = auto.ControlFromHandle(hwnd)
        n = 0
        for el, depth in auto.WalkControl(win, includeTop=False, maxDepth=30):
            n += 1
            if n > max_el:
                break
            name = el.Name
            if not name or len(name) > 120:
                continue
            for m in ent_re.findall(name):
                if m not in entities:
                    entities.append(m)
            am = ACC_RE.match(name.strip())
            if am and am.group(1) not in accounts:
                accounts.append(am.group(1))
            if '公众号' in name and len(name) < 60 and name not in misc:
                misc.append(name)
    except Exception as e:
        return {'entities': entities, 'accounts': accounts, 'misc': misc, 'uia_err': str(e)}
    return {'entities': entities, 'accounts': accounts, 'misc': misc[:12], 'uia_err': None}

# ---------- 单查询流程 ----------
def do_query(q, main_pid, search_pid, ent_prefix, shots_dir):
    mains = windows_of(main_pid)
    if not mains:
        return {'q': q, 'error': 'no_main_window(微信主窗口被隐藏/未登录)'}
    mh, l, t, r, b = mains[0]
    if not force_foreground(mh):
        return {'q': q, 'error': 'foreground_fail(用户正在操作电脑)'}
    for h, *_ in windows_of(search_pid):
        try: win32gui.PostMessage(h, 0x0010, 0, 0)
        except Exception: pass
    time.sleep(0.8)
    click(l + 0.12 * (r - l), t + 0.06 * (b - t))   # 主窗口搜索框 ≈ 12%宽/6%高
    time.sleep(0.6)
    if not paste_text(q):
        return {'q': q, 'error': 'clipboard_fail'}
    ctrl_v(); time.sleep(0.5)
    key(0x0D); key(0x0D, True)
    sh = None
    for _ in range(12):
        time.sleep(1.0)
        wins = windows_of(search_pid)
        if wins:
            sh = wins[0][0]; break
    if sh is None:
        return {'q': q, 'error': 'no_search_window'}
    time.sleep(2.2 + random.random() * 0.8)
    uia = read_uia(sh, ent_prefix)
    png = None
    if shots_dir:
        os.makedirs(shots_dir, exist_ok=True)
        png = os.path.join(shots_dir, re.sub(r'[^\u4e00-\u9fa5A-Za-z0-9]', '_', q) + '.png')
        try: capture(sh, png)
        except Exception: png = None
    try: win32gui.PostMessage(sh, 0x0010, 0, 0)
    except Exception: pass
    return {'q': q, 'ts': time.strftime('%H:%M:%S'), 'entities': uia['entities'],
            'accounts': uia['accounts'], 'misc': uia['misc'],
            'uia_err': uia['uia_err'], 'png': png, 'error': None}

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--queries', required=True, help='json: [{"q":..,"unit":..}] 或每行一个查询词的txt')
    ap.add_argument('--out', required=True, help='结果jsonl(断点续跑)')
    ap.add_argument('--entity-prefix', required=True, help='认证主体公司前缀, 如 XX集团YY省有限公司')
    ap.add_argument('--shots', default=None, help='截图目录(证据存档)')
    ap.add_argument('--max-attempts', type=int, default=2, help='NOHIT定稿重试次数')
    args = ap.parse_args()

    pids = find_pids_by_names(['Weixin.exe', 'WeChatAppEx.exe'])
    if 'Weixin.exe' not in pids:
        print('ERR: 未发现微信PC客户端(Weixin.exe), 请先登录'); sys.exit(1)
    main_pid = pids['Weixin.exe']
    search_pid = pids.get('WeChatAppEx.exe')
    if not search_pid:
        # 首次搜索时才出现, 先跑一次探针查询探测
        search_pid = None
    print(f'main_pid={main_pid} search_pid={search_pid}(可为空,首查后自动出现)')

    with open(args.queries, encoding='utf-8') as f:
        raw = f.read().strip()
    if raw.startswith('['):
        queries = [d['q'] if isinstance(d, dict) else d for d in json.loads(raw)]
    else:
        queries = [l.strip() for l in raw.splitlines() if l.strip()]

    # 断点: 有结果 或 完整跑过>=max_attempts次
    hits, runs = set(), {}
    if os.path.exists(args.out):
        with open(args.out, encoding='utf-8') as f:
            for line in f:
                try:
                    d = json.loads(line)
                    if d.get('entities') or d.get('accounts'):
                        hits.add(d['q'])
                    elif not d.get('error'):
                        runs[d['q']] = runs.get(d['q'], 0) + 1
                except Exception:
                    pass
    done = hits | {q for q, n in runs.items() if n >= args.max_attempts}

    for i, q in enumerate(queries):
        if q in done:
            print(f'[{i+1}/{len(queries)}] SKIP {q}'); continue
        if search_pid is None:
            # 探针: 查一个词让WeChatAppEx出现
            do_query(q, main_pid, -1, args.entity_prefix, args.shots)
            pids = find_pids_by_names(['WeChatAppEx.exe'])
            search_pid = pids.get('WeChatAppEx.exe')
            if not search_pid:
                print(f'[{i+1}] {q} 探针失败: 搜索窗口进程未出现'); continue
        res = do_query(q, main_pid, search_pid, args.entity_prefix, args.shots)
        with open(args.out, 'a', encoding='utf-8') as f:
            f.write(json.dumps(res, ensure_ascii=False) + '\n')
        tag = 'OK ' if (res.get('entities') or res.get('accounts')) else ('NOHIT ' if not res.get('error') else 'ERR ')
        print(f"[{i+1}/{len(queries)}] {tag}{q} ents={res.get('entities')} acc={res.get('accounts')} err={res.get('error')}")
        sys.stdout.flush()
        time.sleep(2.5 + random.random() * 2.5)
    print('DONE')

if __name__ == '__main__':
    main()
