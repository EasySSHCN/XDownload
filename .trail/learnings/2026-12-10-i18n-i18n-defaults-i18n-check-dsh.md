---
title: i18n：I18N_DEFAULTS 兜底键 = 发版包里的静默中文（i18n-check 查不出）
author: DSH
date: 2026-12-10
branch: main
id: l-0267bd28
scope: repo
status: active
src: agent
touches:
  - "internal/webui/dist/app.js#I18N_DEFAULTS"
  - "internal/webui/dist/app.js#applySettingsI18n"
  - internal/webui/dist/index.html
  - scripts/i18n-check.js
  - internal/i18n/locales/en.json
  - internal/i18n/i18n.go
  - web/dist/locales/en.json
---

## Decided
- 发版包的四语言真源是 `internal/i18n/locales/*.json`（`internal/i18n/i18n.go` 用 `go:embed` 嵌入；运行时与 `I18N_DEFAULTS` 合并）。只存在于 `internal/webui/dist/app.js#I18N_DEFAULTS` 而不在 locales 里的键，在非中文界面显示中文兜底，且 `scripts/i18n-check.js` 只比对四个 locales 文件的键集合，查不出这种缺口。
- 2026-12-10 审查时发现 22 个这类键（`update.no_notes`、`conflict.dlg_title/exists_hint/choose_*`、`hash.title/expected_ph/ok/mismatch/bad_format/none_hint`、`update.notes_expand/collapse`、`sysassoc.*`、`settings.seed_*`、`task.elapsed`、`task.sort_hint`），已全部补进 locales（现 228 键 = 121 + 22 + 18 个 `fb.*` + 67 个 `m.*`）。译文取自前端工作副本 `web/dist/locales` 的既有条目（zh-CN 原文逐一比对无漂移），`task.elapsed`/`task.sort_hint` 为新补译。
- 另外，设置页有一批「无 data-i18n 的硬编码中文」靠 `app.js#applySettingsI18n` 的中文原文→译文词典（EN/TW/KO）翻译；下载页「路径」分组、路径「浏览…」按钮、「检查更新」按钮、删除确认框标题/取消、路径输入框 placeholder 原先都不在词典/选择器里，已并入。
- 意见反馈对话框 `#dlg-fb`（桌面与手机端「我的 → 意见反馈」共用）整体走 `data-i18n` / `data-i18n-ph` + `fb.*` 词条（FB-I18N-20261210）；类型下拉 `<option>` 的 `value` 固定为中文原文（随 RPC `xdownload.sendFeedback` 原样上报、归档脚本据此分类），只有显示文案随语言。手机端 `#fb-count` 在 `.dlg-actions` 之外，需单独补 `min-height: 44px`。

## Why
- 手机版设置页是桌面分组的克隆，克隆文案的翻译完全依赖桌面这套机制；桌面漏译 = 手机端 en/ko 直接露出中文。发版构建 `scripts/build-single-portable.ps1` 会用 `internal/i18n/locales` 覆盖 dist 的 locales，所以只改 `web/dist/locales` 或只改 `I18N_DEFAULTS` 都到不了发版包。

## Tried and ruled out
- 不做「手机端专用词条绕过」：克隆页文案改走 `m.*` 会与桌面孪生双份维护，且解决不了 `update.no_notes` 这类 JS 写入的文本。
- 不靠 A/B 像素比对发现漏译：zh-CN 界面下漏译不可见，A/B 必须同时看 en（本次 en 的 15 个差异视图全部是补译后的预期变化）。

- 反馈类型选项不做「显示文案即上报值」：切到 en 后上报的是英文类型，归档脚本按中文分类会错位。

## Watch out
- 新增桌面文案时三处同改：`index.html` 中文原文 + `applySettingsI18n` 的 EN/TW/KO 词典与选择器（或给节点加 `data-i18n` 并补 4 个 locales 的三副本），并在 en/ko 下人工过一遍设置页与各对话框。
- 一次性写入的静态文本（如升级页「暂无更新说明。」、关于页反馈行）不会随语言切换重刷，需要在该函数里按当前语言重刷；克隆页里若镜像了一份，注意别与原件重复显示。
- 仍为纯中文的共享面（未修，待排期）：目录选择器快捷入口名（由引擎 `xdownload.listDir` 返回「桌面 Desktop」等）、更新横幅文案模板与「立即升级/稍后」按钮、升级进度阶段文案（手机端基本不可达）。
- 验证脚本经验：分段轮询 2s 定时器首个 tick 会把 segCache 写入并重绘（行内分段条出现与否造成 A/B 假阳性），截图前先 `renderTasks` 并等过一个 tick；手机端打开详情做平台断言时用「等待」分段里的暂停任务，别用会下载完成的活动任务。
