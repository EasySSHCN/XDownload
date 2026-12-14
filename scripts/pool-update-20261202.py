# -*- coding: utf-8 -*-
# pool-update-20261202.py —— R-20261129-026/R-20261202-002 发布前留痕（json.load→modify→dump，
# 与 pool-close.py 同机制：脚本化 JSON 修改，禁止手工内联拼接）
import json, io, os, sys
try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass
POOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "reqpool", "requirements-pool.json")
with io.open(POOL, encoding="utf-8-sig") as f:
    pool = json.load(f)
now = "2026-12-02T19:21:00"
for it in pool["items"]:
    if it["id"] == "R-20261129-026":
        it["status"] = "已开发"
        it.setdefault("statusHistory", []).append({
            "status": "已开发", "at": now,
            "note": "P 盘干净环境（P:\\xd-icon-verify，单实例无冲突）v1.3.0 实测：STEP 全链走通、native window opened、窗口正常显示——现行架构（屏幕外出生 + NC-Region 300ms 超时弃置 + 旧 WebView 进程清理）已根治该挂死，随 v1.3.0 关闭"})
    if it["id"] == "R-20261202-002":
        it["status"] = "已开发"
        it.setdefault("statusHistory", []).append({
            "status": "已开发", "at": now,
            "note": "跟随制对齐执行：desktop 壳 tauri.conf.json / android-shell build.gradle.kts / harmony app.json5 三处 versionName=1.3.0、versionCode=1030000（公式 major×1000000+minor×10000+patch×100+子流水）；APK/HAP 实际打包随移动端构建流水线（本批配置先行对齐）"})
with io.open(POOL, "w", encoding="utf-8") as f:
    json.dump(pool, f, ensure_ascii=False, indent=4)
with io.open(POOL, encoding="utf-8-sig") as f:
    chk = json.load(f)
for x in chk["items"]:
    if x["id"] in ("R-20261129-026", "R-20261202-002"):
        print(x["id"], "->", x["status"], "| history:", len(x["statusHistory"]))
