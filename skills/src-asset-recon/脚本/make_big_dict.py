# -*- coding: utf-8 -*-
"""make_big_dict — 模式三用大字典: 基础字典 + 组合变形(api-xx/xx-api/xx2/xx-v2/xx-uat等) + 拼音常用词"""
import os
import itertools

here = os.path.dirname(os.path.abspath(__file__))
base = [w.strip() for w in open(os.path.join(here, "子域字典.txt"), encoding="utf-8") if w.strip()]

# 高频核心词(组合的种子, 控制组合爆炸)
CORE = ["api", "app", "admin", "web", "www", "h5", "m", "open", "gateway", "bff", "data",
        "user", "pay", "order", "auth", "sso", "login", "test", "dev", "uat", "stg", "pre",
        "gray", "prod", "inner", "out", "service", "svc", "task", "job", "mq", "cache",
        "search", "file", "img", "cdn", "static", "console", "portal", "manage", "internal", "oa"]

PINYIN = ["caiwu", "renshi", "xiaoshou", "kefu", "yunying", "shichang", "fengkong", "shenji",
          "caigou", "wuliu", "cangku", "mendian", "huiyuan", "dingdan", "fapiao", "baoxiao",
          "gongzi", "kaoqin", "peixun", "zhaoxin", "bangong", "huiyi", "gonggao", "shenpi",
          "hetong", "kehu", "shanghu", "daili", "jiameng", "fenxiao", "tuiguang", "huodong",
          "youhui", "duihuan", "jifen", "qianbao", "zhanghu", "anquan", "weihu", "jiqun",
          "jiance", "peizhi", "rizhi", "jianguan", "shuju", "tongji", "baobiao", "daoru",
          "ceshi", "yanfa", "chanpin", "xinzeng", "gengxin", "fabu", "shangxian", "huishou"]

out = set(base) | set(PINYIN)
# 两两组合: {a}-{b} 与 {a}{b}
for a, b in itertools.product(CORE, repeat=2):
    if a != b:
        out.add(f"{a}-{b}")
        out.add(f"{a}{b}")
# 数字后缀
for w in CORE:
    for n in ("2", "3", "v2", "v3", "1", "01", "new", "old", "bak", "tmp"):
        out.add(f"{w}{n}")

big = sorted(out)
dst = os.path.join(here, "子域字典_大.txt")
open(dst, "w", encoding="utf-8").write("\n".join(big) + "\n")
print(f"基础{len(base)} → 大字典{len(big)} -> 子域字典_大.txt")
