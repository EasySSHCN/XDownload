# XDownload v1.0.0-beta（内测版）发布说明

发布日期：2026-11-27　|　通道：beta（内测）　|　许可证：MIT
交付位置（本机内测）：`C:\Users\dev\Desktop\XDownload\xdownload.exe`

## 交付物
| 文件 | 说明 |
|---|---|
| `xdownload.exe` | 单文件 32.9MB：Tauri 2 壳 + Go 引擎 + BT 子系统（内嵌自释放）|
| `xdownload.exe.sha256` | SHA-256 校验 |
| `xdownload-api.exe` | 官网 API 服务（升级分发/trackers/遥测/反馈）|
| `website/`（仓库内） | 四语言官网 + 后台管理页（xdownload.cn 部署源）|

## v1.0-beta 全阶段功能总览
### 引擎（Go core sidecar）
- HTTP(S)/FTP 动态分段多线程（4→32 自适应、指数退避、断点续传 5s 落盘）
- BT/磁力（anacrolix/torrent，DHT/LPD/PEX，做种比例/限时策略）
- aria2 兼容 JSON-RPC + WebSocket 实时推送（500ms 快照）
- 多源竞速（EWMA 评分）、`.xd` 迁移文件、SQLite-ready 持久化接口

### 桌面壳（Tauri 2，EasySSH 同构）
- 原生窗口、关 X 全退、双击单实例唤起
- 设置页（EasySSH 同构布局）：工作区[常规/外观/下载/BT/网络] + 系统[升级/关于]，改动即时保存，开机自启动（注册表）
- 升级横幅：检查/立即升级/稍后；升级业务：暂停任务→分段下载→SHA256+Ed25519 验签→自替换→重启
- 启动遥测（匿名 cid，opt-out 关闭自动检查即停）+ 页脚「意见反馈」→ 官网 API

### 官网（xdownload.cn 部署源）
- 四语言（zh/en/ko/tw）× 首页/下载/更新日志/文档/皮肤市场
- 后台管理 admin.html（EasySSH/EasyRDP 同构）：登录+图形验证码、客户端统计、使用反馈、官网访客统计、官网更新记录、用户日志、操作日志、管理员留痕、版本发布管理（versions.json 在线编辑）、邮箱设置、修改账号、退出登录
- API 服务 `/v1/update/check | download | trackers | telemetry | feedback`

### 扩展（MV3，XDownload/extension/）
- 右键链接下载转交 + 自动接管浏览器下载（扩展名过滤）+ 在线状态徽标

## 升级签名链
- 公钥注入：构建期 `-X update.PubKeyHex=<public.key>`
- 私钥：`secrets/keys/private.key` 离线保管（P0-SEC-20261203 移出 git；历史提交仍含旧 key，公开发布前必须换钥）（正式版发布前必须更换为发布专用密钥并对构建机隔离）
- 校验：升级器对分发包做 SHA-256 + Ed25519 双重验证，任一失败即删包终止

## v1.0 正式版发布前待办（手动内测通过后）
1. 更换发布专用签名密钥（当前为内测开发密钥）；
2. 代码签名证书 Authenticode 签名（消除 SmartScreen）；
3. BT 组件体积优化（UPX 或按需分发，当前 32.9MB 超 20MB 指标）；
4. 官网部署：静态站至 Cloudflare Pages + xdownload-api 上线 + DNS；
5. 剩余打磨：嗅探、tracker 评分、SQLite 持久化切换、Win7/arm64。

## 回滚
任何版本异常：关闭程序 → 用旧版本 exe 覆盖（数据目录通用）。
