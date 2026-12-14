# -*- coding: utf-8 -*-
# pool-update-R-20261203-002-server.py —— X-01 服务器侧 S1-S5 下线完成补记
# （json.load→modify→dump，与 pool-close.py 同机制：脚本化 JSON 修改，禁止手工内联拼接）
import json, io, os, sys
try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass
POOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "reqpool", "requirements-pool.json")
with io.open(POOL, encoding="utf-8-sig") as f:
    pool = json.load(f)
now = "2026-12-04T00:50:00"
for it in pool["items"]:
    if it["id"] == "R-20261203-002":
        it.setdefault("statusHistory", []).append({
            "status": "已开发", "at": now,
            "note": "服务器侧 S1-S5 下线执行完成（原计划随下次发布，提前落地）：①S4 api 域 OTA PHP 路由 2026-11-28 api-protect.conf 已封死，官网域 conf 增补 location ^~ /API/update/ deny all（备份 bak-ota-retire-202612040037，nginx -t 过后 reload），双域 check.php 实测 403、/v1/update/check 200 主路由保留；②S1 API/update 整目录（check.php+check+8×bak）mv 归档 /www/backup/ota-envelope-retired-20261204/API-update，全程零 rm，md5 集合前后校验 PASS；③S2 信封主密钥两候选路径实测均不存在，运行引用随归档清零；④S3 全 webroot 零后台写清单实现，收编只读=现状成立，写入统一走 regen-ota.ps1 v3 单一签名入口；⑤线上 latest.json（v1.3.1，并行会话 12-03 已发）就地补签：sign-manifest→回填→verify-manifest 回环 OK→bak-202612040040 原子替换，四字段未动；⑥断言全 PASS：线上 version=v1.3.1/sha256=e1373c89…/size=23032832/sig=a0323916…（128 hex），服务器端+本地公网双路 SIG-ASSERT PASS，xd-tools verify-manifest 对线上响应 manifest verify OK，信封 grep OTA 链路命中清零（fb/遥测信封活功能例外）；⑦证据 docs/release/server-offboard-evidence-R-20261203-002.md，回滚路径已留档（nginx 备份+latest.json.bak-202612040038）。"})
with io.open(POOL, "w", encoding="utf-8") as f:
    json.dump(pool, f, ensure_ascii=False, indent=4)
with io.open(POOL, encoding="utf-8-sig") as f:
    chk = json.load(f)
for x in chk["items"]:
    if x["id"] == "R-20261203-002":
        print(x["id"], "->", x["status"], "| history:", len(x["statusHistory"]))
