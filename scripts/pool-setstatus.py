# -*- coding: utf-8 -*-
# pool-setstatus.py —— XDownload 需求池状态收口（受控词表 + statusHistory 追加 + 写后读回复核）
# 用法:
#   python scripts\pool-setstatus.py -i R-20261205-015 -s 暂缓 -n "决策暂缓：R-007 HLS 已落地，排列下一批次首项"
#   python scripts\pool-setstatus.py -i R-20261209-001 -s 完成发布 -n "下架处置闭环（线上 404/干净 200 抽验）"
# 允许状态: 记录/待开发/已开发/暂缓/拒绝/完成发布（完成发布不在此脚本写 releaseVersion，请用 pool-close.py）
import argparse, json, os, sys, datetime

try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

HERE = os.path.dirname(os.path.abspath(__file__))
REQ = os.path.dirname(HERE)
DEFAULT_POOL = os.path.join(REQ, "reqpool", "requirements-pool.json")
DEFAULT_LOG = os.path.join(REQ, "reqpool", "pool-setstatus.log")
ALLOWED = {"记录", "待开发", "已开发", "暂缓", "拒绝"}  # 完成发布归 pool-close.py（必带 releaseVersion），本工具拒绝该状态

ap = argparse.ArgumentParser()
ap.add_argument("-i", "--id", required=True)
ap.add_argument("-s", "--status", required=True)
ap.add_argument("-n", "--note", default="")
ap.add_argument("--pool", default=DEFAULT_POOL)
ap.add_argument("--log", default=DEFAULT_LOG)
a = ap.parse_args()

def log(msg):
    with open(a.log, "a", encoding="utf-8") as f:
        f.write("- %s %s\n" % (datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S"), msg))

if a.status not in ALLOWED:
    print("✗ status 不在受控词表: %s" % a.status); sys.exit(1)
if not os.path.exists(a.pool):
    print("✗ 池文件不存在: %s" % a.pool); sys.exit(1)

pool = json.load(open(a.pool, encoding="utf-8-sig"))
items = pool.get("items") or []
target = next((x for x in items if x.get("id") == a.id), None)
if target is None:
    print("✗ 条目不存在: %s" % a.id); log("失败 %s 不存在" % a.id); sys.exit(1)
if target.get("status") == a.status:
    print("ℹ %s 已是目标状态 %s（幂等跳过）" % (a.id, a.status)); sys.exit(0)

target["status"] = a.status
hist = target.setdefault("statusHistory", [])
hist.append({"status": a.status, "note": a.note or "pool-setstatus 收口", "at": datetime.datetime.now().strftime("%Y-%m-%dT%H:%M:%S")})
if a.status != "完成发布" and "releaseVersion" in target:
    # 非完成发布不得携带 releaseVersion（与 pool-add 护栏一致）
    target.pop("releaseVersion", None)

tmp = a.pool + ".tmp"
with open(tmp, "w", encoding="utf-8") as fh:
    json.dump(pool, fh, ensure_ascii=False, indent=4)
os.replace(tmp, a.pool)

chk = json.load(open(a.pool, encoding="utf-8-sig"))
cur = next((x for x in chk.get("items", []) if x.get("id") == a.id), None)
if not cur or cur.get("status") != a.status:
    print("✗ 写后读回复核失败"); log("失败 %s 复核不一致" % a.id); sys.exit(1)
print("✅ %s → %s（复核通过）" % (a.id, a.status))
log("成功 %s → %s：%s" % (a.id, a.status, a.note))
