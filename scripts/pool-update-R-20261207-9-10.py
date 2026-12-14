# -*- coding: utf-8 -*-
# pool-update-R-20261207-9-10.py —— R-20261207-009/010 状态流转 待开发→已开发
# (2026-12-07 实施 + GLM-5.4 终审 PASS,未发布待批次合入;发布时由 pool-close.py 正常关闭)
import json, io

P = "reqpool/requirements-pool.json"
pool = json.load(io.open(P, encoding="utf-8-sig"))
n = 0
for it in pool["items"]:
    if it["id"] in ("R-20261207-009", "R-20261207-010") and it["status"] == "待开发":
        it["status"] = "已开发"
        it.setdefault("statusHistory", []).append({
            "status": "已开发", "at": "2026-12-07T17:45:00",
            "note": "实施+GLM-5.4 终审 PASS(修复清单见 docs/dev/R-20261207-终审报告.md 同批),未发布待批次合入"})
        n += 1
json.dump(pool, io.open(P, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
chk = json.load(io.open(P, encoding="utf-8-sig"))
for it in chk["items"]:
    if it["id"] in ("R-20261207-009", "R-20261207-010"):
        print(it["id"], "->", it["status"])
print("updated:", n)