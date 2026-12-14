# XDownload v1.0 正式版发布清单（内测通过后执行）

前置：v1.0-beta 基线内测验收完成（2026-11-28 基线冻结）。

## ✅ 已完成（2026-11-28 本机执行）
- [x] 正式 Ed25519 密钥对生成（内测密钥归档 `keys/beta-archive-20261127/`）
- [x] 公钥注入重建 v1.0.0：`build.ps1 -Version v1.0.0 -Sign -Deploy`
- [x] Ed25519 对安装包签名（`exe.sig`，`xd-tools verify` 校验 OK）
- [x] 冒烟门禁 PASS（产物/四标记/启动 8 秒双进程+16800 监听）
- [x] 资产五件套 + SHA256SUMS（`website-release/releases/v1.0.0/`）
- [x] `versions/latest.json`（version/sha256/size/signature 全量填充）
- [x] 官网下载页版本回写（5 页 v1.0.0-beta → v1.0.0）
- [x] 客户端默认启用升级链（BaseURL=api.xdownload.cn + 自动检查）

## ⏳ 待人工执行（需服务器/账号权限）

## 3. 官网上线
- [ ] `website-release/website/` 部署至托管，绑定 xdownload.cn（HTTPS）
- [ ] `xdownload-api.exe` 上线 api.xdownload.cn（反代+TLS+限速）
- [ ] `versions/latest.json` 填正式版 SHA-256 + 签名
- [ ] admin.html 默认账号修改 + 登录锁定
- [ ] 四语言页面内容审校（zh-CN/zh-TW/en/ko）

## 4. 客户端启用升级链
- [ ] 用户端 config.json：`update.base_url = https://api.xdownload.cn`
- [ ] 端到端演练：发布 v1.0.1 → 老版本横幅提示 → 一键升级 → 验签 → 自替换重启

## 5. 发布物
- [ ] 官网下载页校验值更新
- [ ] 更新日志（changelog 四语言）
- [ ] RELEASE-v1.0.md 发布说明
- [ ] GitHub/Gitee 仓库公开（可选）

## 6. 回滚预案
- 保留 v1.0-beta 包与 versions/latest.json 历史版本；
- 升级验签失败自动删除升级包并保持旧版本运行（已实现）；
- 官网 API 故障时客户端静默降级为无更新状态（已实现）。
