# XDownload 网关部署说明（Linux · 网关代下模式）

> 版本基线：随 harmony 壳 v1.3.0（versionCode 1030000）
> 三件产物：`xdownload-api-linux`（服务器引擎）、`xdownload-api.exe`（Windows 本地版）、`web-deploy.tar.gz`（WebUI 静态包，引擎已内嵌，无需单独部署）

## 架构

```
手机壳（ArkWeb, cn.xdownload.mobile）
   │  https://api.xdownload.cn/ui/?token=<RPC_TOKEN>
   ▼
nginx（TLS 终结 · 443）
   │  反代 http://127.0.0.1:16800（含 /ui/ 静态 + RPC + WS upgrade）
   ▼
xdownload-api-linux --headless（只绑 127.0.0.1，不出公网）
```

桌面版 Go 引擎无法在鸿蒙手机上运行，因此服务器跑 headless 引擎，手机 ArkWeb 全屏加载引擎 WebUI 远程操控——与桌面壳（Tauri + WebView2 加载 `127.0.0.1:16800/ui/?token=`）行为对齐。

## 前置条件

- 一台公网 Linux 服务器（x86_64），开放 80/443
- 域名 `SERVER_HOST`（示例 `api.xdownload.cn`）A 记录指向服务器 IP
- nginx、openssl 已安装；TLS 证书（推荐 certbot 签 Let's Encrypt）
- 产物 `xdownload-api-linux` 已上传至服务器

## 手动部署（nohup 快速版）

```bash
# 1) 上传并赋权
scp xdownload-api-linux root@SERVER_HOST:/opt/xdownload/
ssh root@SERVER_HOST
cd /opt/xdownload
chmod +x xdownload-api-linux

# 2) 生成随机 rpc-token（勿用弱值、勿裸奔）
TOKEN=$(openssl rand -hex 16)
echo "$TOKEN" > /opt/xdownload/rpc-token.txt && chmod 600 /opt/xdownload/rpc-token.txt

# 3) 启动 headless 引擎（仅绑 127.0.0.1；--portable --dir 让数据/下载落安装目录持久盘）
nohup ./xdownload-api-linux --headless --rpc-port 16800 --rpc-token "$TOKEN" \
  --portable --dir /opt/xdownload/downloads \
  > /var/log/xdownload-api.log 2>&1 &
echo $! > /opt/xdownload/api.pid

# 4) 本机自检（引擎已强制 /ui/ 静态页与全部 RPC 读接口 token 鉴权）
curl -s -o /dev/null -w '%{http_code}\n' "http://127.0.0.1:16800/ui/?token=$TOKEN"   # 期待 200
curl -s -o /dev/null -w '%{http_code}\n' "http://127.0.0.1:16800/ui/"               # 无 token 期待 401
```

## 手动部署（systemd 常驻版，推荐）

`/etc/systemd/system/xdownload.service`：

```ini
[Unit]
Description=XDownload Gateway Engine (headless)
After=network.target

[Service]
Type=simple
WorkingDirectory=/opt/xdownload
Environment=RPC_PORT=16800
Environment=RPC_TOKEN=<把 openssl rand -hex 16 的结果粘到这里>
ExecStart=/opt/xdownload/xdownload-api-linux --headless --rpc-port ${RPC_PORT} --rpc-token ${RPC_TOKEN} --portable --dir /opt/xdownload/downloads
Restart=always
RestartSec=3
User=root
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/opt/xdownload /var/log

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload
systemctl enable --now xdownload
systemctl status xdownload --no-pager
journalctl -u xdownload -n 50 --no-pager   # 看日志
```

## nginx 反代（含 /ui/ 与 WebSocket upgrade）

`/etc/nginx/conf.d/xdownload.conf`：

```nginx
# WebSocket upgrade 映射（conf.d 属 http 块，可直接放 map）
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    server_name api.xdownload.cn;
    return 301 https://$host$request_uri;          # 强制跳 HTTPS
}

server {
    listen 443 ssl;
    http2 on;
    server_name api.xdownload.cn;

    ssl_certificate     /etc/letsencrypt/live/api.xdownload.cn/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/api.xdownload.cn/privkey.pem;
    ssl_protocols       TLSv1.2 TLSv1.3;

    location / {
        proxy_pass http://127.0.0.1:16800;         # 引擎 WebUI(/ui/) 与 RPC 全走这里
        proxy_http_version 1.1;
        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # WebSocket 升级（WebUI 任务列表实时刷新）
        proxy_set_header Upgrade    $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        proxy_buffering off;
        client_max_body_size 0;                    # 下载相关上传/分块不设上限
    }
}
```

```bash
nginx -t && systemctl reload nginx
# certbot 签证书（若未有）：
# certbot --nginx -d api.xdownload.cn
```

## 安全项（必读 · token 鉴权勿裸奔）

1. **引擎只绑 127.0.0.1**：`--rpc-port 16800` 配合默认监听回环；绝不要加 `0.0.0.0` 监听参数，外网只暴露 443。
2. **强随机 token**：`openssl rand -hex 16`（32 hex 字符）；禁止 `token=123456`、禁止空 token 上线。引擎以 `--rpc-token` 显式注入后，`/ui/` 静态页、WS 与全部 RPC 读接口（`aria2.tell*`/`getGlobalStat` 等）均要求 token——query `?token=` 或首访下发的 `xd_token` cookie 二选一，缺失一律 **401**（不再是匿名可读 200）。
3. **TLS 强制**：80 → 301 → 443；`ssl_protocols TLSv1.2 TLSv1.3`。
4. **防火墙最小暴露**：`ufw allow 22,80,443/tcp && ufw enable`；16800 不允许外网访问（`ufw deny 16800` 兜底）。
5. **token 分发**：token 只进手机 APP 的「RPC Token」输入框（经 `?token=` 附到 WebUI 会话）；不要硬编码进网页或仓库。
6. **日志与轮转**：nohup 版配 logrotate 切 `/var/log/xdownload-api.log`；systemd 版用 journalctl。
7. **可选加固**：fail2ban 防爆破；nginx `limit_req` 对 `/api/` 限流；定期轮换 token（重启引擎 + APP 重配）。
8. **数据目录持久化**：启动参数带 `--portable --dir <INSTALL_DIR>/downloads`——配置/任务库落 `<INSTALL_DIR>/config`（systemd `ProtectSystem=strict` 下在 `ReadWritePaths` 白名单内），下载文件落 `<INSTALL_DIR>/downloads`；未加时 Linux 无 `APPDATA` 会退到 `/tmp/xdownload`（易失 + strict 模式只读即启动失败）。
9. **admin-key 勿上命令行**（KEY-SRC-20261203）：`--admin-key <hex>` 在 `ps`/`/proc/*/cmdline` 全局可见；生产经 `XDOWNLOAD_ADMIN_KEY` 环境变量（systemd `EnvironmentFile`）或 `<dataDir>/admin.key` 文件（chmod 600）注入，引擎读取顺序 flag > env > file。

## 一键部署脚本

```bash
# 与 xdownload-api-linux 同目录上传 deploy-gateway-linux.sh 后：
SERVER_HOST=api.xdownload.cn bash deploy-gateway-linux.sh
# 全参数示例：
SERVER_HOST=api.xdownload.cn RPC_PORT=16800 RPC_TOKEN=$(openssl rand -hex 16) \
TLS_CERT=/etc/letsencrypt/live/api.xdownload.cn/fullchain.pem \
TLS_KEY=/etc/letsencrypt/live/api.xdownload.cn/privkey.pem \
bash deploy-gateway-linux.sh
```

脚本默认 systemd 常驻；`USE_NOHUP=1` 时走 nohup 快速版。执行结束会打印 `TOKEN`，**立即抄走并填入手机 APP**。

## 手机端配置

1. 打开 XDownload → 网关配置页
2. 网关 WebUI 地址：`https://api.xdownload.cn/ui/`
3. RPC Token：粘贴服务器上的 token（**网关模式必填**——引擎以 `--rpc-token` 启动后 `/ui/` 静态页与 RPC 读接口均鉴权，留空将 401）
4. 点「连接测试」→ 期待绿色「可达 · HTTP 200 · xxms」
5. 点「保存并进入」→ 全屏加载引擎 WebUI（支持外部链接自动跳系统浏览器；加载失败有错误页可重试/重新配置）

也可用 adb/自动化预填：`aa start -a EntryAbility -b cn.xdownload.mobile --ps gateway_url "https://api.xdownload.cn/ui/" --ps rpc_token "<TOKEN>"`。

## 验收清单

- [ ] `curl https://api.xdownload.cn/ui/?token=$TOKEN` 返回 200 且是 WebUI HTML
- [ ] 无 token 访问 `/ui/` 被引擎 **401** 拒绝（读接口鉴权已生效：`aria2.tellActive` 等裸读同样 401）
- [ ] WebSocket：`websocat "wss://api.xdownload.cn/ws?token=$TOKEN"` 能握手（WebUI 实时刷新不空转）
- [ ] 手机 APP 连接测试显示「可达 · HTTP 200」
- [ ] 手机 APP 全屏加载出下载管理界面，添加任务能真实下载（服务器侧 `ss -tp | grep 16800` 可见引擎出口连接）
- [ ] `ss -tlnp | grep 16800` 只看到 `127.0.0.1:16800`，无 `0.0.0.0` 监听

## 故障排查

| 现象 | 排查 |
| --- | --- |
| APP「连接失败 · Couldn't connect to server」 | `systemctl status xdownload`；`curl 127.0.0.1:16800/ui/` 本机通不通；nginx 是否 reload |
| 手机可达但 WebUI 白屏 | 浏览器直开 `https://api.xdownload.cn/ui/?token=` 看 console；检查 nginx 是否缓冲了 SSE/WS（`proxy_buffering off`） |
| 401/403 循环 | token 不匹配；URL 已带旧 `?token=` 会优先用旧值，重新配置清除 |
| WS 一直重连 | `map $http_upgrade` 缺失或 `proxy_read_timeout` 太短 |
| 证书报错 | `certbot renew --dry-run`；APP 侧由系统证书库校验，自签名需换有效证书 |

## 存储配额与管理端点（GWSRV-QUOTA / GWSRV-ADMIN-20261203）

### 磁盘配额

- 引擎启动参数 `--quota-gb <N>`：**下载空间配额（GB），0=不限（默认）**；网关部署脚本默认 `QUOTA_GB=20`。
- 生效规则（`aria2.addUri` / `xdownload.addUri` 创建入口前置检查）：
  1. 物理磁盘水位硬保护：downloads 所在盘剩余 **< 1GB 无条件拒绝**（防配额外因素写满服务器）；
  2. 配额：downloads 目录已用 ≥ 配额 → 拒绝创建，RPC 错误 `code=-32001 quota_exceeded`，message 含已用/配额数字与释放指引。
- 新任务大小不计入预估（按 0 计）：配额语义为「已用字节上限」，超配额即拒新任务。
- WebUI 顶栏下方自动显示配额进度条（`xdownload.quotaStatus` RPC，30s 节流刷新；≥90% 转红色；桌面不限时隐藏）。
- 空间释放：任务列表「删除」→ 选「删除记录和文件」即删除服务器侧文件；管理台也可一键 `POST /admin/cleanup`。

### 管理端点（官网管理台用）

启用方式（KEY-SRC-20261203 安全强化，**勿再经 `--admin-key` 命令行传参——同机 `ps` 可见**）：
部署脚本自动生成密钥并双通道注入，引擎读取顺序 **flag（保留兼容）> 环境变量 `XDOWNLOAD_ADMIN_KEY` > `<dataDir>/admin.key` 文件**：

1. systemd 版：`EnvironmentFile=/opt/xdownload/rpc.env` 内 `XDOWNLOAD_ADMIN_KEY=<hex>` 注入进程环境（ps 不可见）；
2. 文件兜底（nohup 版即走此路）：`/opt/xdownload/config/admin.key`（`--portable` 时引擎 dataDir=`/opt/xdownload/config`），chmod 600。

鉴权：请求头 `X-Admin-Key`；CORS 固定白名单 `https://xdownload.cn`（含 OPTIONS 预检 204）。

| 端点 | 方法 | 说明 |
| --- | --- | --- |
| `/admin/status` | GET | `{"usedBytes","quotaBytes","diskFreeBytes","paused","tasks":{"total","active","done"},"engineVersion"}` |
| `/admin/quota` | POST `{"quotaGb":20}` | 运行时改配额（0=不限），`{"ok":true,"quotaBytes":...}` |
| `/admin/pause` | POST `{"paused":true}` | 暂停=拒绝新 addUri（现有任务继续跑完）；状态持久化引擎重启保持；addUri 返回 `-32001 gateway_paused` |
| `/admin/cleanup` | POST `{"keepActive":true}` | 删除全部已完成/已停止任务及其已下载文件，`{"ok":true,"removedTasks":n,"freedBytes":n}` |

curl 示例：

```bash
KEY=$(cat /opt/xdownload/config/admin.key)
curl -s -H "X-Admin-Key: $KEY" http://127.0.0.1:16800/admin/status
curl -s -X POST -H "X-Admin-Key: $KEY" -H "Content-Type: application/json" \
     -d '{"quotaGb":50}' http://127.0.0.1:16800/admin/quota
curl -s -X POST -H "X-Admin-Key: $KEY" -H "Content-Type: application/json" \
     -d '{"keepActive":true}' http://127.0.0.1:16800/admin/cleanup
```

> 调参：改默认配额 = `QUOTA_GB=<N> bash deploy-gateway-linux.sh` 重跑，或运行时 `POST /admin/quota`。

### 文件回传手机（FILEDL-20261203）

- 引擎 `GET /file?taskId=<gid>`：复用 WebUI token 门禁（`?token=` / `xd_token` cookie），`http.ServeContent` 流式输出（原生 Range 断点续传 + Content-Length），`Content-Disposition` 携带原文件名（RFC 5987）。路径仅来自已登记任务产物，无任意路径遍历面；未完成/文件缺失返回 404 JSON。
- WebUI 已完成任务行「回传到手机」按钮（仅 App 壳注入 `window.nxd` 桥时渲染）→ 壳侧 `nxd.downloadTask(taskId, fileName)` 流式下载到 `filesDir/downloads/`，进度经 `window.nxdOnProgress(gid, pct)` 回推按钮百分比，完成后发系统通知。BT 多文件任务暂不支持回传（报告遗留项）。
