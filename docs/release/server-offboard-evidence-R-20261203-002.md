# 服务器侧 OTA 信封遗迹下线 —— 执行证据（R-20261203-002 / X-01）

> 执行：xd-srv-offboard worker；时间窗 2026-12-04 00:33–00:45 (+08:00)。
> 唯一操作规程：docs/release/服务器侧待下线清单-OTA信封遗迹-R-20261203-002.md。
> 远端：root@198.2.231.95（host V20260410070605-001.peta-sv02.raksmart.com，aaPanel）。
> SSH 口径照抄 scripts/regen-ota.ps1 L48-51（key 拷 %TEMP% + icacls 收权）；远端命令一律脚本文件 + `bash -s` 管道（release-log L312 教训）；本次实战将管道升级为 **base64 管道**（`echo <b64> | base64 -d | bash`，见文末"偏差与教训"④）。
> 硬约束遵守：删除前先归档 mv（全程零 rm）；nginx 改动先 cp 备份 + nginx -t 通过才 reload；latest.json 替换前 cp -a 备份；reqpool/ 零改动；无 git commit/push；仓库仅动 release-log.md、下线清单执行记录节、本证据文件。

---

## 步骤 1 —— 核实现状（00:33:53–00:41）

### 1.1 并行会话保护检查（线上版本探针）

`cat /www/wwwroot/xdownload-api-data/releases/versions/latest.json`（探针时刻）：

```json
{
    "version":  "v1.3.1",
    "channel":  "stable",
    "full":  {
                 "url":  "https://api.xdownload.cn/v1/update/download/v1.3.1/XDownload-1.3.1-portable.exe",
                 "sha256":  "e1373c89cf312af75ac0fdf7898fad48d44179b64b587312c5b3bac1f55df51f",
                 "size":  23032832,
                 "signature":  "38356436…1307"
             }
}
```

- 当前线上版本 **v1.3.1，无顶层 sig 字段**。
- `releases/v1.3.1/` mtime = Dec 3 13:41，latest.json = Dec 3 13:42；探针时刻 12-04 00:33，距部署约 11 小时 → **v1.3.1 发布已完成（非上传中）**。按任务约束"按当时线上版本就地处理，不与其抢写"执行 6a 就地补签。
- 本地 `dist\` 为空 → dist\v1.3.1 四件套不齐 → 6a 优先路径（regen-ota.ps1 -Version）不可用，走就地签名分支（与 regen-ota.ps1 L99-103 同手法）。
- 网关直连 `curl 127.0.0.1:8455/v1/update/check` 与公网同形态（无 sig）——网关原样吐文件，与清单记载一致。
- release-log L322（12-03 23:15 [dev-machine] 条目）印证：X-01 客户端验签代码 23:15 才完成，v1.3.1 部署时（13:42）无 sig 属当时正常状态，本次补签即让线上提前具备 sig。

### 1.2 nginx -T OTA 相关行（grep 'check\.php|update'）

```
813:  # 官网 PHP 的 /api/*（check.php/…）…        ← easyrdp.cn.conf 内注释（别家项目）
1396: location ~* ^/(download|feedback|stats|visit|captcha|gateway|update)(/|$) { deny all; }   ← extension/xdownload.cn/api-protect.conf
1401: location = /v1/update/download/latest/xdownload.exe { return 302 …v1.0.1…; }              ← extension/xdownload.cn/latest-redirect.conf
```

- api.xdownload.cn 站点 = `/www/server/panel/vhost/nginx/xdownload.cn.conf`（server 块 L94-135）+ `extension/xdownload.cn/*.conf` 三个 include。
- **nginx -T 中没有任何指向 check.php 的 location**：api 域 `api-protect.conf`（2026-11-28 部署）已 `deny all` 掉 `/update/` 路径与全部 `\.php$` → S4 在 api 域早已是摘除完成态。
- 官网域（xdownload.cn:443 server 块 L19-93）`include enable-php-82.conf;`（L48）通用 PHP handler：`location ~ [^/]\.php(/|$) { try_files $uri =404; fastcgi_pass …; }`。

### 1.3 S1 遗迹存在性（find /www/wwwroot）

```
/www/wwwroot/xdownload.cn/API/update/check.php      ← S1 目标（本项目）
/www/wwwroot/xdownload.cn/API/update/check          ← 静态信封文件（595B）
/www/wwwroot/xdownload.cn/API/update/check.bak-*    ← 8 个历史备份
/www/wwwroot/easyrdp.cn/api/update/check.php|keys.php|keys.example.php  ← easyrdp 项目，非本清单范围，未动
/www/wwwroot/easyrdp.cn/api/stats/updates.php                            ← easyrdp，未动
```

### 1.4 check.php 实现研读（5034B，104 行，Nov 28 08:13）

- 机制：读同目录静态信封文件 `check`（AES-256-GCM+HMAC-SHA256 时效信封）→ 校验 `v==1 && alg=='A256GCM-HS256'` → 用主密钥 HKDF(macKey) 刷新 ts 并重签 HMAC → 附加 download_ticket → 回传。
- 密钥候选（L51-54，明文写死）：`/www/wwwroot/data/update-keys.json`、`/opt/dsh/workspace/easyssh-site/tools/update-keys.json`。
- **实测 `check` 静态文件内容 = 纯 v1.2.8 Manifest JSON**（12-02 07:43 重写，595B）→ `json_decode` 后 `v!=1` 走 L36 `echo $raw` 原样透传 → **信封代码路径自 12-02 起为死路**，check.php 实际行为=回放冻结 v1.2.8 清单（curl https://xdownload.cn/API/update/check.php 实测 200 返回该 JSON，url 指向 xdownload.cn/downloads/）。

### 1.5 公网 curl（本地直发，探针时刻）

`curl https://api.xdownload.cn/v1/update/check?ver=0.0.1`（与 full 参数版一致）：

```json
{"channel":"stable","full":{"sha256":"e1373c89cf…f51f","signature":"38356436…1307","size":23032832,"url":"https://api.xdownload.cn/v1/update/download/v1.3.1/XDownload-1.3.1-portable.exe"},"version":"v1.3.1"}
```

### 1.6 其余核实

- **S5 镜像**：`xdownload.cn/versions/latest.json`（615B，Dec 3 14:17）= v1.3.1 与网关同内容、无 sig；`xdownload.cn/downloads/latest.json`（624B，Dec 3 14:19）= **v1.3.0**（release-log 14:19:11 v1.3.0 官网部署节点条目对应产物）。均为静态非 OTA 消费面。
- **S3 线索**：DEPLOY.md L56"versions/latest.json 由发布管理后台在线编辑"属 v1.0.0-beta 时代老部署包说明（对应 xdownload-api.exe Windows 方案，非现网架构）；全 webroot `grep -rIl 'latest\.json'` **零 PHP 命中**（仅 changelog.html/site-updates.json/文档命中）。
- 网关服务：`systemctl is-active xdownload-api` → active。

---

## 步骤 2 —— S4 摘路由（00:37，已执行）

变更对象：官网域 `/www/server/panel/vhost/nginx/xdownload.cn.conf`（api 域无 OTA PHP location 可摘，维持原状）。

1. 备份：`cp -a xdownload.cn.conf xdownload.cn.conf.bak-ota-retire-202612040037`（5366B，原样）。
2. 插入（幂等检查后，`include enable-php-82.conf;` 行后）：

```nginx
    # R-20261203-002 S4: OTA envelope retired -- /API/update/* permanently denied (check.php archived to /www/backup/ota-envelope-retired-*)
    location ^~ /API/update/ { deny all; }
    location ^~ /api/update/ { deny all; }
```

3. `nginx -t`：syntax is ok / test is successful → `nginx -s reload` 成功。
4. reload 后验证（归档前）：
   - `xdownload.cn/API/update/check.php` → **403**
   - `xdownload.cn/api/update/check` → **403**
   - `api.xdownload.cn/v1/update/check` → **200**（主路由保留 ✓）

**nginx diff 摘要**：仅净增 3 行（1 注释 + 2 location deny），无删除无改写；api 域与 `/v1/`、`/gw/`、`/download` 等活路由零影响。回滚 = 恢复 .bak-ota-retire-202612040037 后 reload。

---

## 步骤 3 —— S1 归档后删除（00:37，已执行，零 rm）

- 归档目录：`/www/backup/ota-envelope-retired-20261204/`（chmod 700, root:root）。
- 迁移动作：`mv /www/wwwroot/xdownload.cn/API/update /www/backup/ota-envelope-retired-20261204/API-update`（整目录）。
- 迁移前指纹（pre-move-md5sums.txt，610B）：

```
0067dc6f3ea4dd3f09c6dce11b4da509  update/check.bak-202612020743
6e5f42e5674e25bbf6ded0c3b7200365  update/check
6e5f42e5674e25bbf6ded0c3b7200365  update/check.bak-202612021129 … 202612031417（7 份同内容）
f886e81e072c99950579611a67cb5b52  update/check.php
```

- 完整性复验（集合级 md5 diff）：**ARCHIVE-INTEGRITY(set-level): PASS**（首轮逐行 DIFF 为排序方法瑕疵——sort 键不同导致同一 md5 位置漂移，集合一致）。
- webroot `API/` 复查：update 目录消失，admin/captcha/download/feedback/gateway/stats/visit 活功能目录原样。
- 归档后双域验证：`xdownload.cn/API/update/check.php` → 403；`api.xdownload.cn/API/update/check.php` → 403。

**归档路径清单**：

| 内容 | 路径 |
|---|---|
| OTA 信封 PHP 链整目录（check.php/check/8×bak） | `/www/backup/ota-envelope-retired-20261204/API-update/` |
| 迁移前指纹 | `/www/backup/ota-envelope-retired-20261204/pre-move-md5sums.txt` |
| nginx conf 改前备份 | `/www/server/panel/vhost/nginx/xdownload.cn.conf.bak-ota-retire-202612040037` |
| latest.json 改前备份 | `/www/wwwroot/xdownload-api-data/releases/versions/latest.json.bak-202612040038` |

---

## 步骤 4 —— S2 密钥处置（已核实结案）

- check.php 候选密钥路径实测：`ls /www/wwwroot/data` → **No such file or directory**；`ls /opt/dsh/workspace/easyssh-site/tools/update-keys.json` → **No such file or directory**（`/opt/dsh/workspace` 顶层亦无该文件）。
- 结论：**服务器上无信封主密钥文件可归档**（与 release-log L309"密钥只在 PHP 站点侧"互证；12-02 check 静态文件改纯 JSON 时密钥已被清离）。
- 运行配置移除：密钥引用唯一载体 = check.php（已随 S1 归档，运行面引用清零）。
- 泄露口径：check.php 代码明文写死候选密钥路径且曾入库/入文档 → 按已泄露口径处理；X-01 落地后该密钥已无攻击面（客户端只认 Ed25519 清单签名），仅清洁度归档。归档目录 chmod 700 root 收权。

---

## 步骤 5 —— S3 管理后台对齐（核实结案：收编只读=现状成立）

- 全 webroot `grep -rIl 'latest\.json'`：零 PHP 命中（admin.html 前端亦无该字样）。
- 后台 PHP 写文件能力核查（`file_put_contents|fopen w`，排除附件上传）：命中仅 download/token.php（DL_SECRET 自维护）、feedback/common.php（反馈库）、stats/common.php（统计库）、visit/common.php（访客库）、admin/ipwhitelist.php（白名单）——**零 latest.json、零 xdownload-api-data 引用**（`grep -rIn 'xdownload-api-data' /www/wwwroot/xdownload.cn` 无命中）。
- 结论：服务器上不存在"发布后台在线编辑 latest.json"实现（DEPLOY.md L56 为老方案文档的计划项）→ **无可禁用的写入口，收编为只读即现状**；清单写入一律走本地 `scripts/regen-ota.ps1` v3 单一签名入口（本次补签即经其同款 `xd-tools sign-manifest` 执行，PS 侧零重实现）。

---

## 步骤 6 —— 线上断言（6a 补签 + 6b 验收，00:42–00:43）

### 6a 就地签名补 sig（v1.3.1）

1. `scp` 下载线上 latest.json → `%TEMP%\xd_offboard\latest.live.json`（615B）。
2. 签名（仓库根，GOTOOLCHAIN=auto，go 在 PATH）：
   `go run ./cmd/xd-tools sign-manifest latest.live.json secrets\keys\manifest-ed25519.private.key`
   → `sig = a0323916a556068ac3614ef09adc49a937d778b1ccabb8e6be0f191eb41fbe213b6abb663742678a2442021328ba0516f25f6f09ffa63770d1a88c75a0d52208`（128 hex）。
3. 回填（regen-ota.ps1 L81-84 手法：尾 `}` 前插 `,\n    "sig": "…"\n}`）→ `latest.signed.json`（760B）；`ConvertFrom-Json` 自检通过。
4. 验签回环：`go run ./cmd/xd-tools verify-manifest latest.signed.json` → **manifest verify OK**（内嵌公钥自检 = 发布机私钥与客户端公钥配对 ✓）。
5. `scp` 上传 → `/tmp/xd_gw_manifest.json`；服务器端原子替换（复刻 regen-ota L99-103）：
   `cd releases/versions; cp -a latest.json latest.json.bak-202612040038; mv /tmp/xd_gw_manifest.json latest.json; chmod 644 latest.json` → `swapped-TS=202612040038`。
   替换后：latest.json 760B（Dec 4 00:38），备份 615B（Dec 3 13:42）就位；/tmp 中转文件已随 mv 消失。
6. 规范串签名内容 = {version,url,sha256,size} 四字段（internal/update.BuildManifestCanonical 与客户端同源），version/sha256/size/url 均未改动——未触碰并行会话 v1.3.1 发布内容本体。

### 6b 验收三断言（全 PASS）

- **sig 形态**：`curl https://api.xdownload.cn/v1/update/check?channel=stable&os=windows&ver=0.0.1` →

```json
{"channel":"stable","full":{"sha256":"e1373c89cf312af75ac0fdf7898fad48d44179b64b587312c5b3bac1f55df51f","signature":"38356436…1307","size":23032832,"url":"https://api.xdownload.cn/v1/update/download/v1.3.1/XDownload-1.3.1-portable.exe"},"sig":"a0323916a556068ac3614ef09adc49a937d778b1ccabb8e6be0f191eb41fbe213b6abb663742678a2442021328ba0516f25f6f09ffa63770d1a88c75a0d52208","version":"v1.3.1"}
```

  - version = **v1.3.1**；sha256 = **e1373c89cf312af75ac0fdf7898fad48d44179b64b587312c5b3bac1f55df51f**；size = **23032832**；sig = **a0323916…d52208**（128 hex，前缀 a0323916a556068ac3614ef09adc49a9）。
  - 服务器本地 curl SIG-ASSERT：**PASS**；本地公网 curl 128-hex 正则断言：**PASS**。
- **验签**：`xd-tools verify-manifest` 对线上响应 → **manifest verify OK / PASS**。
- **信封关键词扫描**（归档后 `grep -RIl 'AES-256-GCM\|信封\|reseal' /www/wwwroot/xdownload.cn`）：`API/update/check.php` **命中清零** ✓。剩余命中分类（全部非 OTA 链路）：
  - fb 反馈信封（活功能，清单明示例外）：`API/feedback/common.php`、`submit.php`、`upload.php`
  - 遥测信封（活功能）：`API/stats/common.php`、`report.php`
  - 前端文档性提及（活页面/发布存档，清单§三口径保留）：`changelog.html` + 8×`.bak-*`（.bak 已被 nginx 404 封禁）、`gen.py`、`manual/feedback.html`、`security.html`

### 老客户端口径验证

- v1.2.8 老客户端 BaseURL=api.xdownload.cn → 网关纯 Manifest+sig（老客户端解析多余 sig 字段无害）。
- v1.2.8 老客户端 BaseURL=xdownload.cn → `/API/update/check.php` 403，升级自然失效 → 符合清单"降级提示可接受"验收口径。

---

## 步骤 7 —— 留痕（已完成）

- `scripts/release-log.md` 追加（CRLF 保持，UTF-8 无 BOM）：
  `- 2026-12-04 00:43:16 [server] 服务器侧 OTA 信封遗迹下线完成（check.php/信封密钥归档，nginx 路由摘除，check 返回纯 Manifest+sig）——…（归档路径/备份名/补签 sig/证据文件指针）`
- 下线清单文档末尾追加"四、执行记录"节：§二.1–.7 逐条 [x] + S5 结论。
- 本证据文件全程落档。

---

## 偏离与教训

1. **6a 走就地签名分支**（清单预设的 regen-ota.ps1 -Version 优先路径因本地 dist 为空不可用）——按任务给定的备选路径完整执行，手法与 regen-ota.ps1 L99-103 完全一致。
2. **S4 在 api 域无 conf 可改**：api-protect.conf（2026-11-28）已实现摘路由，本次未动 api 域 conf，仅在官网域补显式 deny（防止未来有人重新放置 check 文件被路由）。latest-redirect.conf 的 `/v1/update/download/latest/xdownload.exe → 302 v1.0.1` 指向过时旧包，属 OTA 相关但非"指向 PHP"、清单未列，未动（建议后续发布节点顺手更新该 302 目标版本）。
3. **S2 无密钥文件可归档**：两候选路径实测不存在，处置=引用随 check.php 归档消失+按已泄露口径留痕（清单步骤 4 预设动作在现实条件下自然结案）。
4. **本地工具链教训（不影响生产）**：PS 5.1 向 ssh 管道传脚本时，`Set-Content -Encoding UTF8`（BOM）+无 if/fi 块的脚本侥幸可用；含中文的脚本经 `Get-Content`（无 BOM 时按 GBK 误读）或含 if/fi 的 CRLF 脚本（`fi\r` 非法关键字）会炸；`tr -d "\r"` 经 ssh 远端 shell 丢失反斜杠变成 `tr -d r` 删光字母 r。**终局方案=base64 管道（`echo <b64> | base64 -d | bash`），建议沉淀为 L312 教训的升级版**。
5. **范围纪律**：easyrdp.cn 同名 check.php/keys.php 为别家项目遗迹，全程未触碰；`/v1/`、`/gw/`、`/download`、fb/stats/feedback 等活功能零改动。
6. S5 镜像（versions/downloads latest.json）按清单归 S3 后台对齐决定，本次判定为静态非消费面不动；downloads/latest.json 停在 v1.3.0 属 v1.3.1 发布节点的产物口径，留给发布流程（deploy-website.ps1）下一次节点自然覆盖。

## 回滚路径（如需）

- nginx：`cp -a xdownload.cn.conf.bak-ota-retire-202612040037 xdownload.cn.conf && nginx -t && nginx -s reload`
- 清单：`cd /www/wwwroot/xdownload-api-data/releases/versions && cp -a latest.json.bak-202612040038 latest.json && chmod 644 latest.json`（回滚后 check 无 sig，回到 12-03 状态）
- S1：`mv /www/backup/ota-envelope-retired-20261204/API-update /www/wwwroot/xdownload.cn/API/update`（不建议，除非明确要求恢复信封链）
