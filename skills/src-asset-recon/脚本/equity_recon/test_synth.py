# -*- coding: utf-8 -*-
"""合成数据自测(无需网络/Cookie):
1. FakeClient 模拟爱企查数据 -> Engine.run_down 全流程 + 断点续跑(二次运行零请求)
2. make_excel.build_report 出表
3. 断言层级/边/核心控股判定正确
"""
import shutil
import sys
from pathlib import Path

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
BASE = Path(__file__).parent
sys.path.insert(0, str(BASE))

import equity_recon as er

OUT = BASE / "test_out"


def inv(pid, name, ratio):
    d = {"pid": pid, "entName": name, "regRate": ratio,
         "regCapital": "1000万"}
    return d


def bsc(pid, name, status="开业", **kw):
    return {"entName": name, "openStatus": status, "entType": "有限责任公司",
            "unifiedCode": "91110000TEST" + pid[-6:], "legalPerson": "张三",
            "regCapital": "1000万", "paidinCapital": "", "industry": kw.get(
                "industry", "科技"), "district": "北京", "startDate": "2020-01-01",
            "prevEntName": "-"}


FAKE = {
    "search": {"北京京东世纪贸易有限公司":
               {"pid": "R1", "entName": "北京京东世纪贸易有限公司",
                "legalPerson": "许冉", "regCap": "139798万美元",
                "openStatus": "开业"},
               "京东科技旗下某某公司":
               {"pid": "F1", "entName": "京东科技旗下某某公司"}},
    # invest: R1 -> A1/B1 达标, C1 30%不达标, D1 达标但注销, E1 比例未公示
    "invest": {
        "R1": [inv("A1", "京东云计算有限公司", "100"),
               inv("B1", "北京京东叁佰陆拾度电子商务有限公司", "80"),
               inv("C1", "宿迁京东某某贸易有限公司", "30"),
               inv("D1", "上海京刚电子商务有限公司", "100"),
               inv("E1", "比例未公示有限公司", "")],
        "A1": [inv("F1", "京东科技旗下某某公司", "60")],
        "B1": [inv("F1", "京东科技旗下某某公司", "30"),    # F1 双母公司(DAG)
               inv("G1", "京东到家某某公司", "51")],
        "F1": [], "G1": [],
    },
    "basic": {
        "R1": bsc("R1", "北京京东世纪贸易有限公司"),
        "A1": bsc("A1", "京东云计算有限公司"),
        "B1": bsc("B1", "北京京东叁佰陆拾度电子商务有限公司"),
        "C1": bsc("C1", "宿迁京东某某贸易有限公司"),
        "D1": bsc("D1", "上海京刚电子商务有限公司", status="注销"),
        "F1": bsc("F1", "京东科技旗下某某公司", industry="物流"),
    },   # G1 basic 获取失败(模拟接口失败 -> 空)
    # holders (stockchart 附带)
    "holder": {
        "R1": [{"pid": "", "name": "京东香港国际有限公司", "subRate": "100%"}],
        "A1": [{"pid": "R1", "name": "北京京东世纪贸易有限公司", "subRate": "100%"}],
        "B1": [{"pid": "X9", "name": "外部资本有限公司", "subRate": "60%"},
               {"pid": "R1", "name": "北京京东世纪贸易有限公司", "subRate": "40%"}],
        "F1": [{"pid": "A1", "name": "京东云计算有限公司", "subRate": "60%"},
               {"pid": "B1", "name": "北京京东叁佰陆拾度电子商务有限公司",
                "subRate": "30%"}],
    },
}

CFG = {"depth": 3, "min_ratio": 50.0, "keep_unknown_ratio": False,
       "exclude_status": ["注销", "吊销"], "request_interval": [0, 0],
       "max_up_depth": 8, "min_ratio_up": 10.0}


class FakeClient(er.AiqichaClient):
    calls = {"search": 0, "stockchart": 0, "basic": 0}

    def ensure_tokens(self):
        return True

    def search(self, name):
        self.calls["search"] += 1
        return FAKE["search"].get(name)

    def stockchart(self, pid):
        self.calls["stockchart"] += 1
        items = FAKE["invest"].get(pid, [])
        holders = FAKE["holder"].get(pid, [])
        return items, holders, len(items), False

    def basic(self, pid):
        self.calls["basic"] += 1
        b = FAKE["basic"].get(pid)
        if b is None:
            return None, []          # G1: 接口失败
        return b, []


def fresh():
    if OUT.exists():
        shutil.rmtree(OUT)
    OUT.mkdir()


def main():
    fresh()
    store = er.Store(OUT)
    er.Engine(FakeClient(CFG, OUT), CFG, store).run_down(
        ["北京京东世纪贸易有限公司", "不存在的公司哈哈"])

    # ---- 断言采集行为 ----
    # invest: R1(根) A1/B1(L1) F1/G1(L2, 其列表用于发现L3边)
    got_invest = sorted(k for k in store.by_key if k.startswith("invest:"))
    assert got_invest == ["invest:A1", "invest:B1", "invest:F1", "invest:G1",
                          "invest:R1"], got_invest
    # basic: 根 + 达标子节点; G1接口失败不落断点(重跑会补)
    got_basic = sorted(k for k in store.by_key if k.startswith("basic:"))
    assert got_basic == ["basic:A1", "basic:B1", "basic:D1", "basic:F1",
                         "basic:R1"], got_basic
    # holder: 来自 stockchart 附带
    got_holder = sorted(k for k in store.by_key if k.startswith("holder:"))
    assert got_holder == ["holder:A1", "holder:B1", "holder:F1",
                          "holder:R1"], got_holder
    assert store.get("search:不存在的公司哈哈")["hit"] is None

    # ---- 断点续跑: 二次运行零重复请求(失败的basic允许补采) ----
    calls1 = dict(FakeClient.calls)
    er.Engine(FakeClient(CFG, OUT), CFG, er.Store(OUT)).run_down(
        ["北京京东世纪贸易有限公司", "不存在的公司哈哈"])
    assert FakeClient.calls["search"] == calls1["search"], FakeClient.calls
    assert FakeClient.calls["stockchart"] == calls1["stockchart"], FakeClient.calls
    assert FakeClient.calls["basic"] == calls1["basic"] + 1, \
        f"仅应补采失败的G1 basic: {FakeClient.calls}"
    print("[OK] 断点续跑: 零重复请求(仅补采失败项)")

    # ---- 上溯模式 ----
    er.Engine(FakeClient(CFG, OUT), CFG, er.Store(OUT)).run_up(
        ["京东科技旗下某某公司"])
    up = er.Store(OUT).get("up:F1")
    assert up and up["chains"], "上溯链为空"
    print("[OK] 上溯链:", " / ".join(" → ".join(c) for c in up["chains"][:2]))

    # ---- 出表 ----
    import make_excel as me
    out_xlsx = BASE / "test_report.xlsx"
    me.build_report(OUT, CFG, out_xlsx)
    from openpyxl import load_workbook
    wb = load_workbook(out_xlsx)
    print("[OK] sheets:", wb.sheetnames)

    ws = wb["子公司明细"]
    rows = [[c.value for c in r] for r in ws.iter_rows(min_row=5)]
    rows = [r for r in rows if any(r)]
    # A列留白: r[1]=根企业 r[2]=层级 r[3]=子公司 r[7]=状态 r[8]=行业 r[9]=直接母公司
    # r[10]=直接比例 r[11]=集团合计 r[12]=核心控股 r[13]=核心比例 r[14]=归属 r[16]=备注
    names = {(r[2], r[3]) for r in rows}
    print(f"[OK] 明细 {len(rows)} 行:", sorted(names, key=lambda t: (t[0] or 0, t[1] or "")))
    assert (1, "京东云计算有限公司") in names
    assert (1, "北京京东叁佰陆拾度电子商务有限公司") in names
    assert (2, "京东科技旗下某某公司") in names
    assert (2, "京东到家某某公司") in names
    assert not any("宿迁" in n or "上海京刚" in n or "比例未公示" in n
                   for _, n in names), "不达标/注销公司不应出现"
    assert rows[0][7] == "开业" and rows[0][8] == "科技", "状态/行业列应来自basic"
    # B1 核心控股应为外部资本 60%
    b1 = next(r for r in rows if r[3] == "北京京东叁佰陆拾度电子商务有限公司")
    assert b1[12] == "外部资本有限公司" and b1[14] == "外部", (b1[12], b1[14])
    # F1 集团内直接持股合计 = 60+30 = 90% (全量边含未达标30%)
    f1 = next(r for r in rows if r[3] == "京东科技旗下某某公司")
    assert f1[11] == "90%", f1[11]
    # G1 无股东数据 -> 推断(最大投资方 B1 51%)
    g1 = next(r for r in rows if r[3] == "京东到家某某公司")
    assert g1[12] == "北京京东叁佰陆拾度电子商务有限公司" and "推断" in g1[16], g1

    ws4 = wb["未匹配与失败"]
    assert any("不存在的公司哈哈" in str(c.value)
               for r in ws4.iter_rows(min_row=5) for c in r)
    print("\n=== 全部断言通过 ===")


if __name__ == "__main__":
    main()
