---
title: WebUI 三副本同步契约：只改 internal/webui/dist 会被发版构建冲掉
author: DSH
date: 2026-12-10
branch: main
id: l-0dafbd5e
scope: repo
status: active
src: agent
touches:
  - scripts/build-single-portable.ps1
  - internal/webui/dist/app.js
  - internal/webui/dist/app.css
  - internal/i18n/locales/zh-CN.json
  - web/dist/app.js
  - web/dist/locales/zh-CN.json
  - scripts/i18n-check.js
---

## Decided
- WebUI 真源两处：`web/dist/{app.js,app.css,index.html}`（前端工作副本）+ `internal/i18n/locales/*.json`（四语言词条单一来源，`scripts/i18n-check.js` 只校验它）。嵌入副本 `internal/webui/dist/`（go:embed）在 `scripts/build-single-portable.ps1` 第 1 步被删除后由前两者重建（locales 直接用 `internal/i18n/locales` 覆盖）。
- 改 UI 时 `web/dist/*` 与 `internal/webui/dist/*` 必须逐字节一致；词条改 `internal/i18n/locales/*.json` 并同步 `web/dist/locales/*.json`、`internal/webui/dist/locales/*.json`。原因：`go build ./cmd/XDownload` 与 Android `build-engine.ps1` 嵌入的是工作树 `internal/webui/dist`，本地能跑不等于发版产物里有。
- 2026-12-10 手机布局层（MOBUI）审查已回填三处：JS/CSS/HTML → `web/dist/`；67 个 `m.*` 键 → `internal/i18n/locales`（188 键）与 `web/dist/locales`（保留原 20 个桌面键，208 键超集）。

## Tried and ruled out
- 只改 `internal/webui/dist/`（手机布局层初版做法）：本地 go build 可见，但下一次 `build-single-portable.ps1` 会把整层移动布局与 `m.*` 词条抹掉——排除。

## Watch out
- `web/dist/locales` 多出的 20 个桌面键（`hash.*`、`conflict.*`、`sysassoc.*`、`update.notes_*`、`task.sort_hint`、`settings.seed_*`）发布物里被 i18n 覆盖，只靠 app.js `I18N_DEFAULTS` 中文兜底（桌面遗留，非手机布局引入）。
- 引擎有会话级单实例互斥体 `Local\XDownload.SingleInstance`（`main.go`）：测试引擎必须串行；测试数据目录预置 `bt.{dht,lpd,pex,upnp}=false`、`update.auto_check=false`，否则会打路由器 UPnP 映射、连外网查更新。
- headless Edge 桌面像素回归：`app.js` 的分段轮询/详情轮询 2s 定时器会在任意相位重绘表格，截图前必须显式 `await toggleDetail(gid); renderTasks(...)`、`document.getAnimations().forEach(a => a.finish())` 并 blur 焦点，否则出现「DOM 全等但像素差 7%」假阳性。
- 触摸仿真长按后 Chromium 会补发一次合成 click，落点是布局位移后的元素；卡片级 noClickUntil 拦不住，需在根节点捕获阶段按「一次性手势标记」吞掉（`app.js` 手势段 `gestureClick`）。
