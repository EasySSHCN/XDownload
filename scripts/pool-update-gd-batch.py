# -*- coding: utf-8 -*-
# pool-update-gd-batch.py —— GD 融合批次（R-20261205-005~013）状态回写：待开发 → 已开发
# 背景: 2026-12-05 五 worker 并行开发完成，v1.4.0 内测包构建+冒烟 PASS。
#       9 条"待开发"改"已开发"（statusHistory 追加留痕），等 YG 内测确认后随 v1.4.0 正式发布走 pool-close.py 改"完成发布"。
# 合规: 机器池写入走脚本（禁止内联改 JSON），写后读回复核，日志 reqpool\pool-add.log 同目录惯例。
import argparse, json, io, datetime, sys

try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

import os
HERE = os.path.dirname(os.path.abspath(__file__))
DEFAULT_POOL = os.path.join(os.path.dirname(HERE), "reqpool", "requirements-pool.json")

IDS = ["R-20261205-%03d" % n for n in range(5, 14)]  # 005..013 待开发 9 条；014~017 记录不动
NOTE = ("GD融合批次五worker并行开发完成（gd-cli/gd-tls/gd-hls2/gd-accel/gd-frontend）；"
        "契约点全落地（xd-conflict/fileassoc RPC/-32001 file-exists）；"
        "CGO_ENABLED=0 全量单测绿 + build-single-portable v1.4.0 构建+签名+冒烟门禁 PASS；"
        "产物 dist/v1.4.0/XDownload-1.4.0-portable.exe（24.2MB，含 utls +3.2MB），"
        "待 YG 内测确认后随 v1.4.0 正式发布")
NOW = datetime.datetime.now().strftime("%Y-%m-%dT%H:%M:%S")

ap = argparse.ArgumentParser()
ap.add_argument("--pool", default=DEFAULT_POOL)
a = ap.parse_args()

with io.open(a.pool, encoding="utf-8-sig") as f:
    pool = json.load(f)

changed = []
for it in pool.get("items", []):
    if it.get("id") in IDS:
        if it.get("status") != "待开发":
            print("跳过 %s（当前 status=%s，非待开发）" % (it["id"], it.get("status")))
            continue
        it["status"] = "已开发"
        it.setdefault("statusHistory", []).append({"status": "已开发", "at": NOW, "note": NOTE})
        changed.append(it["id"])

pool["items"] = pool.get("items", [])
tmp = a.pool + ".tmp"
with io.open(tmp, "w", encoding="utf-8") as f:
    json.dump(pool, f, ensure_ascii=False, indent=2)
os.replace(tmp, a.pool)

# 写后读回复核
with io.open(a.pool, encoding="utf-8-sig") as f:
    chk = json.load(f)
bad = [i for i in changed if not any(x["id"] == i and x["status"] == "已开发" for x in chk["items"])]
if bad:
    print("复核失败: %s" % bad); sys.exit(1)
print("已回写 %d 条 → 已开发: %s" % (len(changed), ", ".join(changed)))
pending = [x["id"] for x in chk["items"] if x.get("status") in ("记录", "待开发") and "releaseVersion" not in x]
print("池共 %d 条；剩余待处理计数 %d 条（含 4 条 GD 远期记录）" % (len(chk["items"]), len(pending)))
