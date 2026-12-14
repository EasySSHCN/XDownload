# XDownload 发布流程 —— EasySSH/EasyRDP 对比分析与融合方案

> 分析日期：2026-11-28　来源：`EasySSH/scripts/`、`EasyRDP/scripts/`、`.github/workflows/`

## 一、两项目发布流程拆解

### EasySSH（成熟度：★★★★）
```
需求池登记(pool-add) → release-check.ps1 每日巡检(12:00定时)
  → 待开发≥3 → next-version.ps1 算版本 → release-request.json 发布请求
→ 开发 → build-v4-local.ps1 构建
→ smoke-gate.ps1 冒烟门禁（产物存在+版本一致+启动8秒存活；失败写 release-log.md）
→ push-release.ps1（BOM-GATE → 组装交付目录 → 上传发布机 incoming/ → 远程 intake 上线）
→ 发布后回执（send-feedback-receipts 邮件回执反馈者）
```

### EasyRDP（成熟度：★★★★★，在 EasySSH 基础上强化）
```
release.sh 一键 7 步（WSL bash 双兼容）:
 1/7 凭据解密（secrets-vault AES-256-CBC 加密库；GitHub/Gitee token 不落盘）
 2/7 构建+资产打包（package-release.ps1 + make-release-assets.ps1）
 3/7 资产完整性校验（五件套缺一即终止：portable.exe/zip/Gateway.zip/src.tar.gz/SHA256SUMS.txt）
 4/7 git 提交/tag/双平台 push
 5/7 GitHub Release 同步发布
 6/7 Gitee Release 同步发布（幂等删建）
 7/7 OTA 清单签名+升级包加密 + 池状态回写(publish-writeback)
配套:
 - ota-keygen/ota-package/ota-upload：Ed25519 对「规范 JSON 串」签名
   （固定四字段/固定顺序/紧凑无空格）+ AES-256-CTR + HKDF 升级包加密分发
 - release.yml：GitHub Actions 三平台矩阵构建（v* tag 触发）
 - signing/：代码签名证书 pfx + install-dev-cert.ps1
 - publish-writeback：发布后需求池状态回写（写后读复核）
 - check-dl/prune-old-downloads：下载链接拨测 + 旧包清理
```

### 共有机制（两项目一致，属于"标准流程"）
- **需求池双轨**：requirements-pool.json 唯一权威源；状态机 记录→待开发→完成发布
- **三级版本递进规则**（next-version.ps1）：patch 每 3 个可开发需求 +1；patch 满 10 升 minor；
  minor 满 10 升 major；池累计满 10 条触发里程碑（minor+1）
- **release-check 巡检**：防过期护栏（带 releaseVersion 的"记录"条目视为脏数据排除）、
  voided 请求归档不阻塞、邮件通知（outbox 降级）
- **feedback 闭环**：harvest-feedback（每日 08:00/20:00 采集官网反馈 → 垃圾内容启发式过滤
  → 入池）→ send-feedback-receipts（回执邮件）
- **release-log.md 执行记录**：双向回写、留痕 181 天、-SkipSmoke 应急绕过须留痕

## 二、XDownload 现状 vs 差距

| 机制 | EasySSH | EasyRDP | XDownload 现状 | 采纳 |
|---|---|---|---|---|
| 一键构建 | build-v4-local.ps1 | release.sh | ✅ build.ps1（含标记校验，更严） | 保留 |
| 冒烟门禁 | smoke-gate.ps1 | （并入 release.sh） | ❌ 无 | **采纳 S-01** |
| 资产五件套+SUMS | 部分 | ✅ 五件套+完整性校验 | ❌ 仅单 exe+sha256 | **采纳 S-02** |
| 双平台 Release | push-release（发布机） | GitHub+Gitee 幂等 | ❌ 无 | **采纳 S-03** |
| 凭据加密库 | secrets-vault | secrets-vault | ❌ 无 | **采纳 S-04** |
| OTA 清单规范签名 | — | ✅ 规范串签名 | ⚠️ 对 sha256 文件签名（可兼容） | **采纳 S-05** |
| 升级包加密分发 | — | ✅ AES-CTR+HKDF | ❌ 明文 | 后置 v1.1 |
| 需求池+自动触发 | ✅ | ✅+里程碑 | ❌ 无 | **采纳 S-06** |
| 版本三级递进 | ✅ | ✅ | ❌ 手动 | **采纳 S-07** |
| 发布后回写 | ✅ release-log | ✅ 池回写+写后读复核 | ❌ 无 | **采纳 S-08** |
| feedback 闭环 | ✅ 采集+过滤+回执 | ✅ | ⚠️ 仅 admin 页收集 | **采纳 S-09** |
| 站点版本回写 | — | ✅ | ❌ 手动改下载页 | **采纳 S-10** |
| BOM-GATE | ✅ | ✅ | ❌（已踩坑） | **采纳 S-11** |
| 代码签名证书 | — | ✅ pfx+安装脚本 | ❌ 计划中 | 正式版执行 |
| CI 矩阵构建 | ✅ ci.yml | ✅ 三平台 | ❌ 单机 | 后置（单平台） |

## 三、融合后的 XDownload 发布流程（v1.0 正式版起执行）

```
需求/反馈 → reqpool/requirements-pool.json 登记（pool-add）
    ↓ release-check.ps1 每日巡检（待开发≥3 → release-request.json）
开发 → build.ps1 -Version <next> -Sign（一键：校验/测试/构建/标记校验/签名）
    ↓ smoke-gate.ps1（冒烟门禁：启动8秒存活+版本一致；留痕 release-log.md）
release.ps1（一键发布）:
  1. 凭据解密（secrets-vault，token 不落盘）
  2. 资产五件套组装 + SHA256SUMS.txt + 完整性校验
  3. OTA 清单规范串 Ed25519 签名（latest.json）
  4. 部署官网 + API（website-release/ → xdownload.cn）
  5. GitHub + Gitee Release 同步（幂等）
  6. 发布后回写：需求池状态 + 下载页版本号 + release-log.md
    ↓ send-feedback-receipts（反馈回执）
```

## 四、已落地脚本
| 脚本 | 功能 | 来源 |
|---|---|---|
| `scripts/next-version.ps1` | 三级版本递进 | 移植 EasyRDP（规则原样保留） |
| `scripts/release-check.ps1` | 需求池巡检+触发发布请求 | 移植 EasyRDP（适配 XDownload 路径） |
| `scripts/smoke-gate.ps1` | 发版冒烟门禁 | 移植 EasySSH（增加 UI 进程校验） |
| `scripts/release.ps1` | 一键发布 7 步 | 融合 EasyRDP release.sh |
| `scripts/release-log.md` | 发布执行记录 | 采纳 EasySSH 规范 |

## 五、后置项（v1.1+）
- 升级包加密分发（AES-CTR+HKDF，需客户端解密改造）
- GitHub Actions 三平台矩阵（macOS/Linux 版本后）
- 发布机对接模式（push-release 远程 intake；当前单机直发即可）
