# XDownload 官网部署包说明（xdownload.cn）

> **2026-12-13 更正**：原写的 Cloudflare Pages 与四语言子目录（zh-CN/…）+ style.css 属历史打包形态；现行官网为 website/ 下 18 页平铺 HTML + assets/，由 scripts/deploy-website.ps1 scp 到自有服务器（详见手册 §4.1）。

## 包内容
```
website-release/
├── website/            # 静态官网（18 页手写 HTML，scp 部署到自有服务器）
│   ├── index.html      # 根跳转（zh-CN）
│   ├── zh-CN/ zh-TW/ en/ ko/   # 四语言 × index/download/changelog/docs/themes
│   ├── style.css
│   └── admin.html      # 管理后台（用户名/密码/图形验证码登录）
├── xdownload-api.exe   # 官网 API 服务（升级分发/trackers/遥测/反馈）
├── versions/
│   └── latest.json     # 升级清单（Update.BaseURL 指向此服务）
├── releases/
│   └── v1.0.0-beta/
│       ├── XDownload-1.0.0-beta-setup.exe   # 安装包（发布时生成）
│       └── XDownload-1.0.0-beta.exe.sha256  # 校验文件
└── DEPLOY.md           # 本文件
```

## 部署步骤
1. **静态官网**：`website/` 全量上传至托管服务，绑定域名 xdownload.cn（强制 HTTPS）；
2. **API 服务**：`xdownload-api.exe --data D:\xd-api --port 8443` 部署到服务器，
   反向代理 `api.xdownload.cn` → 8443（Nginx/Caddy 终结 TLS）；
   - `/v1/update/check`  升级清单查询
   - `/v1/update/download/{ver}/{file}`  分发包下载
   - `/v1/trackers`  BT tracker 列表
   - `/v1/telemetry`  启动遥测（匿名 cid）
   - `/v1/feedback`  意见反馈（追加写 feedback.json）
3. **升级清单** versions/latest.json 结构（R-20261203-002 起客户端拒收无 `sig` 清单）：
```json
{
  "version": "v1.0.0-beta",
  "channel": "stable",
  "notes": "https://xdownload.cn/zh-CN/changelog.html",
  "full": {
    "url": "https://api.xdownload.cn/v1/update/download/v1.0.0-beta/XDownload-1.0.0-beta.exe",
    "sha256": "<发布包 SHA-256>",
    "size": 32960512,
    "signature": "<xd-tools sign 输出（Ed25519 对 sha256 文件签名）>"
  },
  "sig": "<清单 Ed25519 签名（128 字符 hex；xd-tools sign-manifest 对规范串 {\"version\":..,\"url\":..,\"sha256\":..,\"size\":..} 签名，四字段固定顺序紧凑无空格）>"
}
```
   部署统一走 `scripts/regen-ota.ps1`（v3：签名+验签回环+线上 sig 断言）；手工编辑 latest.json 而不带 `sig` 会导致新版客户端拒绝更新。
4. **客户端启用升级**：用户端 `config/config.json` →
   `"update": { "base_url": "https://api.xdownload.cn", "auto_check": true }`
   重启即启用（横幅 + 检查更新 + 一键升级全链路）；
5. **admin 后台**：`https://xdownload.cn/admin.html`，默认账号部署后立即修改
   （用户名/密码/图形验证码），标签页含客户端统计/使用反馈/访客统计/更新记录/
   用户日志/操作日志/审计留痕/版本发布管理/邮箱设置/修改账号。

## 安全清单（正式版发布前）
- [ ] 更换正式 Ed25519 签名密钥（内测开发密钥废弃，scripts/keys/ 离线保管）
- [ ] Authenticode 代码签名证书签名安装包（消除 SmartScreen 告警）
- [ ] api.xdownload.cn 强制 HTTPS + 请求速率限制
- [ ] admin.html 默认密码修改 + 登录失败锁定
- [ ] versions/latest.json 由发布管理后台在线编辑，操作留痕（R-20261203-002：后台写入必须携带 `sig` 清单签名，否则收编为只读、写清单走 regen-ota.ps1；服务器侧 OTA 信封遗迹下线见 XDownload/docs/release/服务器侧待下线清单-OTA信封遗迹-R-20261203-002.md）
