# -*- coding: utf-8 -*-
"""run_all — 梯度采集一键编排器: --src 目标名 --mode 1/2/3 [--args透传]

模式一(标准档): ②穿透→③备案(含公众号)→④A FOFA→⑤指纹→⑥大表
模式二(增强档): 模式一 + ④B证书 + ④C DNS + ④D历史 + ④E JS提取
模式三(全域档): 模式二 + 子域名大字典爆破 + 全量端口扫描(masscan/nmap, 需预装)

用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/run_all.py --src 某电商SaaS --mode 1
  py -X utf8 SRC资产收集工具包/脚本/run_all.py --src 某电商SaaS --mode 3 --confirm-active

注意:
  - 模式三含主动强扫(全端口), 必须加 --confirm-active 表示已确认授权
  - ①范围解读为人工/浏览器研判环节, 不在本编排器内(先完成①并产出种子后再跑)
  - 每步产物均有断点, 中断重跑自动续
"""
import argparse
import os
import subprocess
import sys

PKG = os.path.dirname(os.path.abspath(__file__))
PY = [sys.executable, "-X", "utf8"]


def run(label, *cmd, check=True):
    print(f"\n########## {label} ##########", flush=True)
    r = subprocess.run(list(cmd), capture_output=True, text=True, encoding="utf-8", errors="replace")
    out = (r.stdout or "")[-2500:]
    print(out)
    if r.returncode != 0 and check:
        print(f"[!!] {label} 失败(退出码{r.returncode}):\n{(r.stderr or '')[-600:]}")
    return r.returncode == 0


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True)
    ap.add_argument("--mode", type=int, choices=[1, 2, 3], default=1)
    ap.add_argument("--confirm-active", action="store_true", help="模式三授权确认(主动扫描)")
    ap.add_argument("--skip", default="", help="跳过的步骤, 逗号分隔: 如 2,3 跳过穿透和备案")
    a = ap.parse_args()
    skip = {s.strip() for s in a.skip.split(",") if s.strip()}

    print(f"[run_all] {a.src} 模式{a.mode} ({'标准' if a.mode == 1 else '增强' if a.mode == 2 else '全域'})")

    # ── ② 股权穿透(需②units文件: 步骤②输出/{src}_units_步骤③.txt 或 equity_recon/units*.txt)
    if "2" not in skip:
        run(f"{a.src} ②股权穿透", *PY, os.path.join(PKG, "equity_recon", "equity_recon.py"),
            "--batch", f"equity_recon/units_{a.src}.txt", "--out", f"equity_recon/output_{a.src}", check=False)

    # ── ③ 备案 + 公众号
    if "3" not in skip:
        for rnd in ("r1", "r2"):
            run(f"{a.src} ③备案网站{rnd}", *PY, os.path.join(PKG, "beian_recon_final", "beian_recon.py"),
                "--batch", f"步骤②输出/{a.src}_units_步骤③.txt", "--tabs", "网站",
                "--out", f"beian_recon_final/output_{a.src}_web_{rnd}", check=False)
        run(f"{a.src} ③备案APP小程序", *PY, os.path.join(PKG, "beian_recon_final", "beian_recon.py"),
            "--batch", f"步骤②输出/{a.src}_units_步骤③.txt",
            "--out", f"beian_recon_final/output_{a.src}_ap", check=False)
        # ── ③B 公众号: searchbiz API(需mp_session.json登录态, 由mp_searchbiz.py login/ff-cookie生成)
        mp_sess = os.path.join(PKG, "公众号通道", "mp_session.json")
        if os.path.exists(mp_sess):
            run(f"{a.src} ③B-1 公众号查询词生成", *PY, os.path.join(PKG, "公众号通道", "mp_gen_queries.py"),
                "--src", a.src, f"--out={a.src}_mp查询.json", check=False)
            run(f"{a.src} ③B-2 公众号批量搜索", *PY, os.path.join(PKG, "公众号通道", "mp_searchbiz.py"),
                "batch", f"{a.src}_mp查询.json", f"--out=步骤③输出/{a.src}_公众号原始.jsonl", check=False)
            print("[③B] 聚合归属判定按提示词③公众号通道节由ZCode执行(品牌规则因目标而异)")
        else:
            run(f"{a.src} ③B公众号(缺登录态, 跳过)", "echo",
                "先执行: 公众号通道/mp_searchbiz.py login (或 ff-cookie <token>) 生成登录态后重跑")
        run(f"{a.src} ③合并出表", *PY, os.path.join(PKG, "step3_merge.py"),
            "--src", a.src, f"--web-r1=beian_recon_final/output_{a.src}_web_r1",
            f"--web-r2=beian_recon_final/output_{a.src}_web_r2",
            f"--ap=beian_recon_final/output_{a.src}_ap", check=False)

    # ── ④A FOFA当前
    run(f"{a.src} ④A FOFA当前", *PY, os.path.join(PKG, "fofa_full_sweep.py"), "--src", a.src, check=False)

    # ── 模式二/三: 扩展通道
    if a.mode >= 2:
        run(f"{a.src} ④B 证书反查", *PY, os.path.join(PKG, "cert_recon.py"), "--src", a.src, check=False)
        run(f"{a.src} ④C DNS探测", *PY, os.path.join(PKG, "dns_probe.py"), "--src", a.src, check=False)
        run(f"{a.src} ④D 历史探测", *PY, os.path.join(PKG, "hist_recon.py"), "--src", a.src, check=False)
        run(f"{a.src} ④E JS提取", *PY, os.path.join(PKG, "js_recon.py"), "--src", a.src, check=False)

    # ── 模式三: OneForAll子域名枚举 (IP端口扫描已按用户要求移除: 扰网, 800pps仍影响家用宽带)
    if a.mode >= 3:
        if not a.confirm_active:
            print("\n[中止] 模式三包含主动子域爆破(OneForAll)。请确认项目授权范围允许后, 加 --confirm-active 重跑。")
            return
        run(f"{a.src} ④C+ OneForAll子域名枚举", *PY, os.path.join(PKG, "全域档", "oneforall_run.py"),
            "--src", a.src, check=False)

    # ── ⑤ 指纹
    run(f"{a.src} ⑤切块", *PY, os.path.join(PKG, "make_tscan_chunks.py"),
        "--src", a.src, "--prefix", a.src.upper()[:2] if a.src.isascii() else "XX", check=False)
    print(f"\n[下一步人工/ZCode动作] ①cd 步骤⑤工作 && cmd /c run_tscan_*.bat  ②step5_aggregate {a.src}=前缀 --urls ...  ③step6_build_master {a.src}")
    print("[run_all 完成]")


if __name__ == "__main__":
    main()
