# -*- coding: utf-8 -*-
# pool-update-gd-batch2.py —— GD 批次内测终验留痕（statusHistory 追加，不改 status）
import json, io, os, datetime, sys

try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

HERE = os.path.dirname(os.path.abspath(__file__))
POOL = os.path.join(os.path.dirname(HERE), "reqpool", "requirements-pool.json")
NOW = datetime.datetime.now().strftime("%Y-%m-%dT%H:%M:%S")
NOTE = ("Windows CLI 内测实测完成（9/9 功能项 PASS）：实测发现并修复 6 缺陷（prepareAdd 空out目录误判冲突/全局ask两级断裂/"
        "TLS配置注入时序/aria2 token形态参数污染/taskStatus缺sha256源/--add不转发主实例）+config BOM容错+CLI纯gid行，"
        "10 个回归单测护栏；终验全绿+冒烟 PASS，报告 docs/release/内测测试报告-GD批次-20261205.md；随 v1.4.0 正式发布生效")

with io.open(POOL, encoding="utf-8-sig") as f:
    pool = json.load(f)

changed = 0
for it in pool.get("items", []):
    if it.get("id") in ("R-20261205-%03d" % n for n in range(5, 14)) or it.get("id") == "R-20261203-002":
        it.setdefault("statusHistory", []).append({"status": it.get("status", "已开发"), "at": NOW, "note": NOTE})
        changed += 1

tmp = POOL + ".tmp"
with io.open(tmp, "w", encoding="utf-8") as f:
    json.dump(pool, f, ensure_ascii=False, indent=2)
os.replace(tmp, POOL)

with io.open(POOL, encoding="utf-8-sig") as f:
    chk = json.load(f)
n = sum(1 for it in chk["items"] if any("内测实测完成" in h.get("note", "") for h in it.get("statusHistory", [])))
print("追加终验留痕 %d 条（写入复核 %d 条命中）" % (changed, n))
