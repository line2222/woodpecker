# -*- coding: utf-8 -*-
"""合并采集结果 -> merged_results.json (供 make_excel.py 出报表)

用法:
    py merge.py                        # 合并本目录下所有 output*/ 的采集结果
    py merge.py --websites 网站数据.xlsx # 额外并入外部网站数据
                                        # (xlsx 列: 公司名称/Domain/SiteLicense/
                                        #  CompanyType/ServiceLicence/UnitName/VerifyTime)
"""
import argparse
import json
from pathlib import Path

BASE = Path(__file__).parent


def classify_licence(licence):
    """备案号后缀权威分类: 末尾A=APP, X=小程序, 其余=网站。"""
    lic = (licence or "").strip()
    if lic.endswith("A"):
        return "APP"
    if lic.endswith("X"):
        return "小程序"
    return "网站"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--websites", help="外部网站数据xlsx(如官网人工导出), 可选")
    args = ap.parse_args()

    rows = []

    # 源1(可选): 外部网站数据
    if args.websites:
        from openpyxl import load_workbook
        wb = load_workbook(args.websites, read_only=True)
        ws = wb["ICP备案信息"] if "ICP备案信息" in wb.sheetnames else wb.worksheets[0]
        n = 0
        for i, r in enumerate(ws.iter_rows(values_only=True), 1):
            if i == 1 or not r[0]:
                continue
            rows.append({
                "单位": str(r[0]).strip(),
                "主办单位": str(r[5]).strip() if len(r) > 5 and r[5] else str(r[0]).strip(),
                "主办单位性质": str(r[3]).strip() if len(r) > 3 and r[3] else "",
                "分类": "网站",
                "服务名称": "",
                "域名": str(r[1]).strip() if r[1] else "",
                "备案号": str(r[4]).strip() if len(r) > 4 and r[4] else "",
                "主体备案号": str(r[2]).strip() if len(r) > 2 and r[2] else "",
                "更新时间": str(r[6])[:10] if len(r) > 6 and r[6] else "",
                "来源": "外部导入",
            })
            n += 1
        print(f"源1(外部网站数据): {n} 条")

    # 源2: 本目录所有采集输出
    n2 = 0
    for f in sorted(BASE.glob("output*/batch_results.jsonl")):
        for l in f.read_text(encoding="utf-8").splitlines():
            if l.strip():
                r = json.loads(l)
                r["分类"] = classify_licence(r["备案号"])
                r["域名"] = r.get("域名", "")
                r["来源"] = "beian_recon采集"
                rows.append(r)
                n2 += 1
    print(f"源2(工具采集): {n2} 条")

    seen, final = set(), []
    for r in rows:
        key = (r["单位"], r["分类"], r["域名"], r["备案号"])
        if key in seen:
            continue
        seen.add(key)
        final.append(r)

    out = BASE / "merged_results.json"
    out.write_text(json.dumps(final, ensure_ascii=False, indent=2), encoding="utf-8")
    cats = {}
    for r in final:
        cats[r["分类"]] = cats.get(r["分类"], 0) + 1
    print(f"合并: {len(final)} 条, 分类 {cats} -> {out.name}")


if __name__ == "__main__":
    main()
