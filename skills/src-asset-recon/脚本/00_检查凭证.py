# -*- coding: utf-8 -*-
"""00_检查凭证 — 管道启动前的凭证就绪检查(只报存在性, 不回显内容)

用法(在工具包父目录即工作区根目录执行):
    py -X utf8 SRC资产收集工具包/脚本/00_检查凭证.py

输出: 每项 [就绪]/[缺失]/[未配置·可选] + 缺失时的填写位置与获取指引编号
退出码: 0=必需项(FOFA Key/爱企查Cookie)就绪, 1=必需项有缺失
        (第3项代理池为可选: ③默认走内置 Rainbow_ICP 免代理; 第4项公众号登录态为可选)
"""
import json
import re
import sys
from pathlib import Path

ROOT = Path.cwd()          # 工作区根目录
PKG = Path(__file__).resolve().parent
GUIDE = "首次配置_凭证说明.md"

def main():
    missing = []

    # 1) FOFA Key (步骤④)
    kf = ROOT / "fofa_key.txt"
    ok = False
    if kf.exists():
        parts = [p for p in kf.read_text(encoding="utf-8").split() if p]
        if len(parts) == 1 and ":" in parts[0]:
            e, k = parts[0].split(":", 1)
        elif len(parts) >= 2:
            e, k = parts[0], parts[1]
        else:
            e, k = "", ""
        ok = (bool(re.fullmatch(r"[^@\s]+@[^@\s]+\.[^@\s]+", (e or "").strip()))
              and bool(re.fullmatch(r"[0-9a-fA-F]{32}", (k or "").strip())))
    print(("[就绪]" if ok else "[缺失]") + " 1. FOFA Key  -> fofa_key.txt (工作区根目录, 一行 `邮箱:Key`)")
    if not ok:
        missing.append(("FOFA Key", "fofa_key.txt",
                        "fofa.info 注册后 个人中心-API 复制Key(32位hex); 文件一行 `邮箱:Key`; 步骤④按返回行扣F点/额度"))

    # 2) 爱企查 Cookie (步骤②)
    cf = PKG / "equity_recon" / "config.json"
    ok = False
    if cf.exists():
        try:
            c = json.loads(cf.read_text(encoding="utf-8")).get("cookie", "")
            ok = "BDUSS" in c and len(c) > 60
        except Exception:
            ok = False
    print(("[就绪]" if ok else "[缺失]") + " 2. 爱企查Cookie -> SRC资产收集工具包/脚本/equity_recon/config.json")
    if not ok:
        missing.append(("爱企查Cookie", "脚本/equity_recon/config.json (由 config.template.json 复制)",
                        "百度账号登录 aiqicha.baidu.com 后 F12 复制整串 Cookie"))

    # 3) 代理池 API (步骤③ 备选通道; 默认 icp_recon/内置Rainbow_ICP 免代理 → 可选)
    bf = PKG / "beian_recon_final" / "config.json"
    ok = False
    if bf.exists():
        try:
            u = json.loads(bf.read_text(encoding="utf-8")).get("proxy_url", "")
            ok = u.startswith("http")
        except Exception:
            ok = False
    print(("[就绪]" if ok else "[未配置·可选]") + " 3. 代理池API(beian_recon备选) -> SRC资产收集工具包/脚本/beian_recon_final/config.json")
    if not ok:
        print("     ③ 默认走 icp_recon.py(内置 Rainbow_ICP 本地OCR, 无需代理); 仅当需 beian_recon 双遍代理通道时才配置")
    # 3b) 内置 Rainbow_ICP
    rp = PKG / "ICP查询" / "main.py"
    print(("[就绪]" if rp.exists() else "[缺失]") + " 3b. ICP查询(Rainbow_ICP) -> SRC资产收集工具包/脚本/ICP查询/main.py")

    # 4) 公众号登录态 (步骤③B, 可选: 缺失仅跳过公众号子步骤)
    mf = PKG / "公众号通道" / "mp_session.json"
    ok = False
    if mf.exists():
        try:
            d = json.loads(mf.read_text(encoding="utf-8"))
            ok = bool(d.get("token")) and "slave_sid" in (d.get("cookies") or {})
        except Exception:
            ok = False
    print(("[就绪]" if ok else "[未配置·可选]") + " 4. 公众号登录态 -> SRC资产收集工具包/脚本/公众号通道/mp_session.json")
    if not ok:
        print("     前置: 需先自己注册一个公众号(mp.weixin.qq.com-立即注册-订阅号-个人主体, 免费~10分钟,")
        print("           需未用过的邮箱+手机+身份证实名; 建议专门注册一个可弃小号)")
        print("     生成: 用该公众号登录后 公众号通道/mp_searchbiz.py login(扫码) 或 ff-cookie <token>;")
        print("     未配置则步骤③B公众号采集跳过, 其余步骤不受影响")

    print("-" * 60)
    if missing:
        print(f"必需凭证缺失 {len(missing)} 项, 获取方法见工具包根目录《{GUIDE}》:")
        for i, (name, where, how) in enumerate(missing, 1):
            print(f"  {i}) {name} -> {where}")
            print(f"     {how}")
        sys.exit(1)
    print("必需凭证全部就绪, 可以开始六步管道。" + ("（公众号通道已就绪）" if ok else "（公众号通道未配置, ③B将跳过）"))

if __name__ == "__main__":
    main()
