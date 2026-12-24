# -*- coding: utf-8 -*-
"""清洗 collect.jsonl 中失败的空 basic 记录(entName为空=接口失败遗留)"""
import json
import sys
from pathlib import Path

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
for d in Path(__file__).parent.glob("output*"):
    f = d / "collect.jsonl"
    if not f.exists():
        continue
    lines = f.read_text(encoding="utf-8").splitlines()
    kept, dropped = [], 0
    for line in lines:
        try:
            rec = json.loads(line)
        except Exception:
            continue
        if rec.get("kind") == "basic" and not (rec.get("basic") or {}).get("entName"):
            dropped += 1
            continue
        kept.append(line)
    if dropped:
        f.write_text("\n".join(kept) + "\n", encoding="utf-8")
    print(f"{d.name}: 保留 {len(kept)} 条, 清除空basic {dropped} 条")
