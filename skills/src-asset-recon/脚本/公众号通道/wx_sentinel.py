# -*- coding: utf-8 -*-
"""
微信直搜哨兵模式 (工具包通用版)
解决痛点: wx_client_search.py 每条查询需抢前台 ~8秒, 用户在用电脑时会被打断。
哨兵模式: 轮询键鼠空闲, 只有空闲>N秒(默认120s)才调起 wx_client_search.py 跑一小批,
用户一回来立即让位(在跑的小批约1分钟内结束)。
依赖: 同 wx_client_search.py
用法:
  py -X utf8 wx_sentinel.py --queries q.json --out wechat_direct.jsonl \
      --entity-prefix "XX集团YY省有限公司" [--shots wx_shots] \
      [--idle 120] [--batch 8] [--hours 6]
"""
import time, json, os, argparse, ctypes, subprocess, sys
import win32gui, win32process

HERE = os.path.dirname(os.path.abspath(__file__))
CLIENT = os.path.join(HERE, 'wx_client_search.py')

class LASTINPUTINFO(ctypes.Structure):
    _fields_ = [('cbSize', ctypes.c_uint), ('dwTime', ctypes.c_uint)]

def idle_seconds():
    li = LASTINPUTINFO(); li.cbSize = ctypes.sizeof(LASTINPUTINFO)
    ctypes.windll.user32.GetLastInputInfo(ctypes.byref(li))
    return (ctypes.windll.kernel32.GetTickCount() - li.dwTime) / 1000.0

def find_weixin_pid():
    """按进程名 Weixin.exe 找主微信pid"""
    import struct
    class PROCESSENTRY32W(ctypes.Structure):
        _fields_ = [('dwSize', ctypes.c_uint), ('cntUsage', ctypes.c_uint),
                    ('th32ProcessID', ctypes.c_uint),
                    ('th32DefaultHeapID', ctypes.POINTER(ctypes.c_ulong)),
                    ('th32ModuleID', ctypes.c_uint), ('cntThreads', ctypes.c_uint),
                    ('th32ParentProcessID', ctypes.c_uint), ('pcPriClassBase', ctypes.c_int),
                    ('dwFlags', ctypes.c_uint), ('szExeFile', ctypes.c_wchar * 260)]
    snap = ctypes.windll.kernel32.CreateToolhelp32Snapshot(2, 0)
    pe = PROCESSENTRY32W(); pe.dwSize = ctypes.sizeof(PROCESSENTRY32W)
    ok = ctypes.windll.kernel32.Process32FirstW(snap, ctypes.byref(pe))
    while ok:
        if pe.szExeFile.lower() == 'weixin.exe':
            ctypes.windll.kernel32.CloseHandle(snap)
            return pe.th32ProcessID
        ok = ctypes.windll.kernel32.Process32NextW(snap, ctypes.byref(pe))
    ctypes.windll.kernel32.CloseHandle(snap)
    return None

def restore_hidden_main(pid):
    """微信收进托盘后窗口只是隐藏, ShowWindow恢复"""
    hits = []
    def cb(h, _):
        if win32process.GetWindowThreadProcessId(h)[1] == pid:
            if win32gui.GetClassName(h) == 'Qt51514QWindowIcon' and win32gui.GetWindowText(h):
                hits.append(h)
    win32gui.EnumWindows(cb, None)
    for h in hits:
        win32gui.ShowWindow(h, 9)
        time.sleep(1.0)
        if win32gui.IsWindowVisible(h):
            return True
    return False

def done_set(out, max_attempts):
    hits, runs = set(), {}
    if os.path.exists(out):
        with open(out, encoding='utf-8') as f:
            for line in f:
                try:
                    d = json.loads(line)
                    if d.get('entities') or d.get('accounts'):
                        hits.add(d['q'])
                    elif not d.get('error'):
                        runs[d['q']] = runs.get(d['q'], 0) + 1
                except Exception:
                    pass
    return hits | {q for q, n in runs.items() if n >= max_attempts}

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--queries', required=True)
    ap.add_argument('--out', required=True)
    ap.add_argument('--entity-prefix', required=True)
    ap.add_argument('--shots', default=None)
    ap.add_argument('--idle', type=int, default=120)
    ap.add_argument('--batch', type=int, default=8)
    ap.add_argument('--hours', type=float, default=6)
    ap.add_argument('--max-attempts', type=int, default=2)
    args = ap.parse_args()

    with open(args.queries, encoding='utf-8') as f:
        raw = f.read().strip()
    if raw.startswith('['):
        queries = [d['q'] if isinstance(d, dict) else d for d in json.loads(raw)]
    else:
        queries = [l.strip() for l in raw.splitlines() if l.strip()]

    deadline = time.time() + args.hours * 3600
    while time.time() < deadline:
        done = done_set(args.out, args.max_attempts)
        rem = [q for q in queries if q not in done]
        if not rem:
            print(time.strftime('%H:%M:%S'), 'ALL DONE')
            break
        idl = idle_seconds()
        print(f"{time.strftime('%H:%M:%S')} idle={idl:.0f}s remaining={len(rem)}", flush=True)
        if idl > args.idle:
            pid = find_weixin_pid()
            if pid and not restore_hidden_main(pid):
                pass  # 未登录或已可见; 让client脚本自行处理
            batch = rem[:args.batch]
            print('  RUN:', batch, flush=True)
            cmd = [sys.executable, '-X', 'utf8', CLIENT,
                   '--queries', args.queries, '--out', args.out,
                   '--entity-prefix', args.entity_prefix]
            if args.shots:
                cmd += ['--shots', args.shots]
            # 只跑这一小批: 临时文件
            import tempfile, io
            with tempfile.NamedTemporaryFile('w', suffix='.json', delete=False, encoding='utf-8') as tf:
                json.dump(batch, tf, ensure_ascii=False)
                tmpq = tf.name
            cmd[cmd.index('--queries') + 1] = tmpq
            try:
                r = subprocess.run(cmd, capture_output=True, text=True, timeout=420,
                                   encoding='utf-8', errors='ignore')
                print(r.stdout, flush=True)
            except subprocess.TimeoutExpired:
                print('  batch timeout', flush=True)
            finally:
                os.remove(tmpq)
            time.sleep(3)
            continue
        time.sleep(45)
    done = done_set(args.out, args.max_attempts)
    print('sentinel exit, remaining:', len([q for q in queries if q not in done]), flush=True)

if __name__ == '__main__':
    main()
