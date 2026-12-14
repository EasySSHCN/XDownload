# -*- coding: utf-8 -*-
# pool-update-R-20261203-002.py —— X-01（OTA 遗迹清理+Ed25519 清单签名统一）实现完成后
# 状态推进：待开发 → 已开发（json.load→modify→dump，与 pool-close.py 同机制：脚本化 JSON 修改，
# 禁止手工内联拼接）。执行后读回复核。
import json, io, os, sys
try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass
POOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "reqpool", "requirements-pool.json")
with io.open(POOL, encoding="utf-8-sig") as f:
    pool = json.load(f)
now = "2026-12-03T23:25:00"
hit = 0
for it in pool["items"]:
    if it["id"] == "R-20261203-002":
        it["status"] = "已开发"
        it.setdefault("statusHistory", []).append({
            "status": "已开发", "at": now,
            "note": "X-01 实现完成并验证：internal/update/update.go 增加 Manifest.Sig 清单级 Ed25519 验签（BuildManifestCanonical 规范串=version/url/sha256/size 固定顺序手工拼接，serde_json 转义语义，fail-closed：缺签名/坏签名/公钥异常一律拒绝+提示手动下载，XDOWNLOAD_ALLOW_UNSIGNED_UPDATE=1 仅开发豁免）；CheckNow 验签门先于版本比较与 min_supported；Asset sign/signature 双字段兼容修复（网关清单文件签名链静默空转的历史坑）；cmd/xd-tools 新增 sign-manifest/verify-manifest（规范串唯一实现点在 internal/update，PS 侧零重实现）；regen-ota.ps1 v3 增加签名+线上 sig 断言+线上响应验签回环；deploy-website/release 遗迹措辞清理；服务器侧 PHP 下线清单 docs/release/服务器侧待下线清单-OTA信封遗迹-R-20261203-002.md（S1-S5+七步）；密钥对 secrets/keys/manifest-ed25519.{private,public}.key（gitignore，公钥已内嵌，X-03 vault 落地后归档）。验证：go test ./internal/update/ 22 用例全绿；CGO_ENABLED=0 go build ./... 与 ./internal/... ./cmd/... 全部 ok；xd-tools 工具级 sign→verify→篡改 size FAILED 回环通过；3 个 PS 脚本 PSParser 零错+UTF-8 BOM。剩余：实际线上生效须下次发布跑 regen-ota v3（含服务器 S1-S5 下线），随版发布时执行。"})
        hit += 1
with io.open(POOL, "w", encoding="utf-8") as f:
    json.dump(pool, f, ensure_ascii=False, indent=4)
with io.open(POOL, encoding="utf-8-sig") as f:
    chk = json.load(f)
for x in chk["items"]:
    if x["id"] == "R-20261203-002":
        print(x["id"], "->", x["status"], "| history:", len(x["statusHistory"]))
print("updated:", hit)
