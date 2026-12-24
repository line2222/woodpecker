# -*- coding: utf-8 -*-
"""make_tscan_chunks — 步骤⑤准备: 切URL为块(10/块) + 生成可断点低频bat

用法(工作区根目录):
  py -X utf8 SRC资产收集工具包/脚本/make_tscan_chunks.py --src 某电商SaaS --prefix YZ

输入: 步骤④输出/{src}_Web资产URL.csv
产物(步骤⑤工作/): urls_{src}_full.txt, chunks/{PREFIX}_NN.txt, run_tscan_{prefix}.bat
前提: 步骤⑤工作/ 下已放置 TscanPlus_Win_Amd64.exe (获取见 README)
"""
import argparse
import csv
import os
from pathlib import Path

ROOT = Path.cwd()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True)
    ap.add_argument("--prefix", required=True, help="块文件前缀(ASCII, 如 YZ/KY/AH)")
    ap.add_argument("--chunk-size", type=int, default=10)
    a = ap.parse_args()

    work = ROOT / "步骤⑤工作"
    work.mkdir(exist_ok=True)
    (work / "chunks").mkdir(exist_ok=True)
    (work / "out").mkdir(exist_ok=True)

    csvp = ROOT / "步骤④输出" / f"{a.src}_Web资产URL.csv"
    rows = list(csv.reader(open(csvp, encoding="utf-8-sig")))
    urls = [r[0] for r in rows[1:] if r]
    (work / f"urls_{a.src}_full.txt").write_text("\n".join(urls) + "\n", encoding="utf-8")

    chunks = [urls[i:i + a.chunk_size] for i in range(0, len(urls), a.chunk_size)]
    names = []
    for i, c in enumerate(chunks, 1):
        name = f"{a.prefix}_{i:02d}"
        names.append(name)
        (work / "chunks" / f"{name}.txt").write_text("\n".join(c) + "\n", encoding="utf-8")

    lines = ["@echo off", 'cd /d "%~dp0"']
    for name in names:
        lines += [
            f"if exist out\\{name}.json (echo [skip] {name} & goto next_{name})",
            f"echo [run ] {name}",
            f"TscanPlus_Win_Amd64.exe -m url -uf chunks\\{name}.txt -finger tiny -wt 10 -pr name -o out\\{name}.json",
            f":next_{name}",
            "ping -n 21 127.0.0.1 >nul",
        ]
    lines.append("echo ALL_DONE")
    bat = work / f"run_tscan_{a.prefix.lower()}.bat"
    bat.write_text("\n".join(lines) + "\n", encoding="ascii", newline="\r\n")
    print(f"chunks: {len(chunks)} ({len(urls)} URLs) -> {bat}")
    print(f"执行: cd 步骤⑤工作 && cmd /c {bat.name}   (中断重跑自动续)")


if __name__ == "__main__":
    main()
