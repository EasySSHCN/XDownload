#!/usr/bin/env bash
# XDownload 网关一键部署（Linux）· 网关代下模式
# 在服务器上与 xdownload-api-linux 同目录执行（root/sudo）：
#   SERVER_HOST=api.xdownload.cn bash deploy-gateway-linux.sh
# 可选参数（均为环境变量占位，未给则取默认或自动生成）：
#   SERVER_HOST   对外域名                    默认 api.xdownload.cn
#   RPC_PORT      引擎 RPC 端口               默认 16800（只绑 127.0.0.1）
#   RPC_TOKEN     rpc-token                   默认 openssl rand -hex 16 自动生成
#   BIN           引擎二进制文件名            默认 xdownload-api-linux
#   INSTALL_DIR   安装目录                    默认 /opt/xdownload
#   TLS_CERT/TLS_KEY  证书路径；两者都存在才写 443 配置，否则仅 80 并提示 certbot
#   USE_NOHUP=1   用 nohup 快速版替代 systemd
#   QUOTA_GB      网关下载空间配额（GB）      默认 20；0=不限（GWSRV-QUOTA-20261203：
#                 引擎 addUri 前置检查 已用≥配额拒绝(code -32001 quota_exceeded)，
#                 且 downloads 所在盘剩余 <1GB 硬保护无条件拒绝）
#   ADMIN_KEY     管理端密钥                  默认 openssl rand -hex 16 自动生成
#                 （GWSRV-ADMIN-20261203：/admin/* 端点 X-Admin-Key 鉴权，
#                 官网管理台配额调整/暂停/清理用；KEY-SRC-20261203 起不再经
#                 --admin-key 命令行传参（同机 ps 可见），改为双通道注入：
#                 ① rpc.env 环境变量 XDOWNLOAD_ADMIN_KEY（systemd EnvironmentFile）
#                 ② <INSTALL_DIR>/config/admin.key 文件 chmod 600（nohup 版走此路）
#                 引擎读取顺序 flag > env > file，两条通道均不暴露在 ps 里）
set -euo pipefail

SERVER_HOST="${SERVER_HOST:-api.xdownload.cn}"
RPC_PORT="${RPC_PORT:-16800}"
RPC_TOKEN="${RPC_TOKEN:-}"
BIND_ADDR="${BIND_ADDR:-127.0.0.1}"           # 引擎监听地址：勿改 0.0.0.0，外网只走 nginx 443
INSTALL_DIR="${INSTALL_DIR:-/opt/xdownload}"
BIN="${BIN:-xdownload-api-linux}"
NGINX_CONF="${NGINX_CONF:-/etc/nginx/conf.d/xdownload.conf}"
TLS_CERT="${TLS_CERT:-/etc/letsencrypt/live/${SERVER_HOST}/fullchain.pem}"
TLS_KEY="${TLS_KEY:-/etc/letsencrypt/live/${SERVER_HOST}/privkey.pem}"
USE_NOHUP="${USE_NOHUP:-0}"
QUOTA_GB="${QUOTA_GB:-20}"
ADMIN_KEY="${ADMIN_KEY:-}"

log() { printf '\n\033[1;33m[*] %s\033[0m\n' "$*"; }
die() { printf '\033[1;31m[!] %s\033[0m\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "请用 root/sudo 运行"
[ -f "$BIN" ] || die "缺少 $BIN（请与本脚本放在同一目录，或用 BIN= 指定路径）"
command -v nginx >/dev/null || die "未安装 nginx（apt install nginx / yum install nginx）"
command -v openssl >/dev/null || die "未安装 openssl"

if [ -z "$RPC_TOKEN" ]; then
  RPC_TOKEN="$(openssl rand -hex 16)"
  log "已自动生成随机 RPC_TOKEN（部署结束会打印，请抄走填入手机 APP）"
fi
if [ -z "$ADMIN_KEY" ]; then
  ADMIN_KEY="$(openssl rand -hex 16)"
  log "已自动生成随机 ADMIN_KEY（/admin/* 管理端点密钥，部署结束会打印）"
fi

log "1/6 安装引擎到 $INSTALL_DIR"
install -d -m 755 "$INSTALL_DIR"
install -m 755 "$BIN" "$INSTALL_DIR/xdownload-api-linux"
umask 077
printf 'RPC_PORT=%s\nRPC_TOKEN=%s\nQUOTA_GB=%s\nXDOWNLOAD_ADMIN_KEY=%s\n' "$RPC_PORT" "$RPC_TOKEN" "$QUOTA_GB" "$ADMIN_KEY" > "$INSTALL_DIR/rpc.env"
# KEY-SRC-20261203：admin key 落 <INSTALL_DIR>/config/admin.key（--portable 时引擎
# dataDir=$INSTALL_DIR/config，引擎按 flag > env > file 顺序自动读取）。
install -d -m 700 "$INSTALL_DIR/config"
printf '%s\n' "$ADMIN_KEY" > "$INSTALL_DIR/config/admin.key"
chmod 600 "$INSTALL_DIR/config/admin.key"

log "2/6 启动 headless 引擎（监听 $BIND_ADDR:$RPC_PORT，仅本机可达；配额 ${QUOTA_GB}GB）"
if [ "$USE_NOHUP" = "1" ]; then
  # nohup 快速版（KEY-SRC-20261203：不再传 --admin-key；引擎从
  # $INSTALL_DIR/config/admin.key 自动读取，ps 命令行无密钥）
  [ -f /var/log/xdownload-api.log ] || touch /var/log/xdownload-api.log
  pkill -f 'xdownload-api-linux --headless' 2>/dev/null || true
  ( cd "$INSTALL_DIR" && nohup ./xdownload-api-linux --headless \
      --rpc-port "$RPC_PORT" --rpc-token "$RPC_TOKEN" \
      --portable --dir "$INSTALL_DIR/downloads" \
      --quota-gb "$QUOTA_GB" \
      >> /var/log/xdownload-api.log 2>&1 & echo $! > "$INSTALL_DIR/api.pid" )
  sleep 2
  [ -f "$INSTALL_DIR/api.pid" ] && kill -0 "$(cat "$INSTALL_DIR/api.pid")" 2>/dev/null \
    || die "引擎启动失败，看 /var/log/xdownload-api.log"
else
  # systemd 常驻版
  cat > /etc/systemd/system/xdownload.service <<EOF
[Unit]
Description=XDownload Gateway Engine (headless)
After=network.target

[Service]
Type=simple
WorkingDirectory=$INSTALL_DIR
EnvironmentFile=$INSTALL_DIR/rpc.env
# KEY-SRC-20261203：ExecStart 不含 --admin-key——XDOWNLOAD_ADMIN_KEY 经
# EnvironmentFile=rpc.env 注入进程环境（ps 不可见）；config/admin.key 文件兜底。
ExecStart=$INSTALL_DIR/xdownload-api-linux --headless --rpc-port \${RPC_PORT} --rpc-token \${RPC_TOKEN} --portable --dir $INSTALL_DIR/downloads --quota-gb \${QUOTA_GB}
Restart=always
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=$INSTALL_DIR /var/log

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable --now xdownload
  sleep 2
  systemctl is-active --quiet xdownload || { journalctl -u xdownload -n 30 --no-pager; die "引擎启动失败，见上方日志"; }
fi

log "3/6 本机自检（$BIND_ADDR:$RPC_PORT）"
code_ok=$(curl -s -o /dev/null -w '%{http_code}' "http://$BIND_ADDR:$RPC_PORT/ui/?token=$RPC_TOKEN" || echo 000)
code_no=$(curl -s -o /dev/null -w '%{http_code}' "http://$BIND_ADDR:$RPC_PORT/ui/" || echo 000)
echo "    带 token: HTTP $code_ok（期待 2xx/3xx）   无 token: HTTP $code_no（期待 401/403）"
case "$code_ok" in 2*|3*) ;; *) die "引擎 /ui/ 自检失败";; esac

log "4/6 写 nginx 反代（$SERVER_HOST → 127.0.0.1:$RPC_PORT，含 /ui/ 与 WS upgrade）"
if [ -f "$TLS_CERT" ] && [ -f "$TLS_KEY" ]; then
  cat > "$NGINX_CONF" <<EOF
map \$http_upgrade \$connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    server_name $SERVER_HOST;
    return 301 https://\$host\$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name $SERVER_HOST;

    ssl_certificate     $TLS_CERT;
    ssl_certificate_key $TLS_KEY;
    ssl_protocols       TLSv1.2 TLSv1.3;

    location / {
        proxy_pass http://$BIND_ADDR:$RPC_PORT;
        proxy_http_version 1.1;
        proxy_set_header Host              \$host;
        proxy_set_header X-Real-IP         \$remote_addr;
        proxy_set_header X-Forwarded-For   \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Upgrade           \$http_upgrade;
        proxy_set_header Connection        \$connection_upgrade;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        proxy_buffering off;
        client_max_body_size 0;
    }
}
EOF
else
  cat > "$NGINX_CONF" <<EOF
map \$http_upgrade \$connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    server_name $SERVER_HOST;

    location / {
        proxy_pass http://$BIND_ADDR:$RPC_PORT;
        proxy_http_version 1.1;
        proxy_set_header Host              \$host;
        proxy_set_header X-Real-IP         \$remote_addr;
        proxy_set_header X-Forwarded-For   \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Upgrade           \$http_upgrade;
        proxy_set_header Connection        \$connection_upgrade;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        proxy_buffering off;
        client_max_body_size 0;
    }
}
EOF
  echo "    [提示] 未找到 TLS 证书：$TLS_CERT / $TLS_KEY"
  echo "    [提示] 当前仅 80 端口 HTTP。签发证书后重跑本脚本即自动启用 443："
  echo "           certbot --nginx -d $SERVER_HOST"
fi

log "5/6 生效 nginx"
nginx -t || die "nginx 配置校验失败：$NGINX_CONF"
systemctl reload nginx 2>/dev/null || systemctl restart nginx || die "nginx reload 失败"

log "6/6 对外自检"
pub_code=$(curl -sk -o /dev/null -w '%{http_code}' "http://127.0.0.1/ui/?token=$RPC_TOKEN" -H "Host: $SERVER_HOST" || echo 000)
echo "    经 nginx 回环: HTTP $pub_code"
listen_line=$(ss -tlnp 2>/dev/null | grep ":$RPC_PORT" || true)
echo "    引擎监听: ${listen_line:-<未知>}"
case "$listen_line" in *0.0.0.0*|*:::*|*\*:${RPC_PORT}*) echo "    [警告] 引擎疑似绑定在通配地址，请立刻改为 127.0.0.1！";; *) echo "    [OK] 引擎仅本机监听";; esac

cat <<EOF

============================================================
  XDownload 网关部署完成
  域名:        https://$SERVER_HOST/ui/
  RPC_TOKEN:   $RPC_TOKEN
  ADMIN_KEY:   $ADMIN_KEY  （/admin/* 管理端点 X-Admin-Key；另存 $INSTALL_DIR/config/admin.key chmod 600 + rpc.env XDOWNLOAD_ADMIN_KEY）
  配额:        下载空间配额 ${QUOTA_GB}GB（--quota-gb；0=不限；管理台可经 POST /admin/quota 运行时调整）
  引擎日志:    $( [ "$USE_NOHUP" = "1" ] && echo "/var/log/xdownload-api.log (pid 文件 $INSTALL_DIR/api.pid)" || echo "journalctl -u xdownload" )
  防火墙建议:  ufw allow 22,80,443/tcp && ufw enable （16800 勿对外放行）
  手机 APP:    网关地址填 https://$SERVER_HOST/ui/ ，RPC Token 填上方 TOKEN
  管理端点:    GET /admin/status · POST /admin/quota|/admin/pause|/admin/cleanup
               （请求头 X-Admin-Key；CORS 白名单 https://xdownload.cn）
============================================================
EOF
