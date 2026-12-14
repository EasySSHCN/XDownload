# -*- coding: utf-8 -*-
# pool-close.py —— XDownload 需求池发布回写(通用,按版本号)
# 用法:
#   python scripts\pool-close.py -v 1.1.2                      # 从 reqpool\release-request.json 读 pendingIds
#   python scripts\pool-close.py -v 1.1.2 -ids R-20261128-008  # 显式指定条目
#   python scripts\pool-close.py -v 1.1.2 --pool <path>        # 指定池文件(测试/干跑)
# 行为:pendingIds 条目 → status=完成发布 + releaseVersion + statusHistory 追加留痕;
#      写后读回复核;日志 reqpool\pool-close.log;完成后删除 release-request.json 标志(--keep-flag 保留)。
import argparse, json, os, io, datetime, sys

# Windows GBK 控制台安全输出（✅/✗ 等字符降级替换而非崩溃）
try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

HERE = os.path.dirname(os.path.abspath(__file__))
REQ = os.path.dirname(HERE)
DEFAULT_POOL = os.path.join(REQ, "reqpool", "requirements-pool.json")
DEFAULT_FLAG = os.path.join(REQ, "reqpool", "release-request.json")
DEFAULT_LOG = os.path.join(REQ, "reqpool", "pool-close.log")

ap = argparse.ArgumentParser()
ap.add_argument("-v", "--version", required=True)
ap.add_argument("-ids", "--ids", nargs="*", default=None)
ap.add_argument("--pool", default=DEFAULT_POOL)
ap.add_argument("--flag", default=DEFAULT_FLAG)
ap.add_argument("--log", default=DEFAULT_LOG)
ap.add_argument("--keep-flag", action="store_true")
a = ap.parse_args()

def log(msg):
    with io.open(a.log, "a", encoding="utf-8") as f:
        f.write("- %s %s\n" % (datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S"), msg))

try:
    with io.open(a.pool, encoding="utf-8-sig") as f:
        pool = json.load(f)

    ids = a.ids
    if not ids:
        if os.path.exists(a.flag):
            with io.open(a.flag, encoding="utf-8-sig") as f:
                flag = json.load(f)
            ids = list(flag.get("pendingIds") or [])
        else:
            print("✗ 未提供 -ids 且标志文件不存在:", a.flag)
            sys.exit(1)
    if not ids:
        print("✗ pendingIds 为空,无可回写条目")
        sys.exit(1)

    now = datetime.datetime.now().strftime("%Y-%m-%dT%H:%M:%S")
    ver = a.version if a.version.startswith("v") else "v" + a.version
    done, missing = [], []
    for it in pool.get("items", []):
        if it.get("id") not in ids:
            continue
        done.append(it)
        it["status"] = "完成发布"
        it["releaseVersion"] = ver
        it.setdefault("statusHistory", []).append(
            {"status": "完成发布", "at": now, "note": "随 %s 发布" % ver})

    found = {it["id"] for it in done}
    missing = [i for i in ids if i not in found]
    if missing:
        log("回写中止:池中未找到条目 %s" % ",".join(missing))
        print("✗ 池中未找到条目:", ",".join(missing))
        sys.exit(1)

    with io.open(a.pool, "w", encoding="utf-8") as f:
        json.dump(pool, f, ensure_ascii=False, indent=4)

    # 写后读回复核
    with io.open(a.pool, encoding="utf-8-sig") as f:
        chk = json.load(f)
    bad = [i for i in ids if not any(
        x.get("id") == i and x.get("status") == "完成发布" and x.get("releaseVersion") == ver
        for x in chk.get("items", []))]
    if bad:
        log("回写复核失败:%s" % ",".join(bad))
        print("✗ 回写复核失败:", ",".join(bad))
        sys.exit(1)

    if not a.keep_flag and os.path.exists(a.flag):
        os.remove(a.flag)

    log("回写完成(%d 条 → 完成发布 %s):%s" % (len(done), ver, ",".join(ids)))
    print("✅ 需求池回写完成(%d 条 → 完成发布 %s)" % (len(done), ver))
except Exception as e:
    log("回写失败: %s" % e)
    print("✗ 回写失败:", e)
    sys.exit(1)
