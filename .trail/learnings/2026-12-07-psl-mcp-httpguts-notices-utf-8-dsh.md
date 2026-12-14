---
title: PSL 判定前必须规约域名；MCP 头校验同源 httpguts；NOTICES 生成须 UTF-8 读 LICENSE 且禁取非许可文件
author: DSH
date: 2026-12-07
branch: main
id: l-cf626fb8
scope: repo
status: active
src: agent
touches:
  - "internal/ext/cookiejar.go#checkScopeDomain"
  - "internal/mcp/tools.go#validateHeader"
---

## Decided
1. `internal/ext/cookiejar.go#checkScopeDomain`（Set-Cookie Domain 属性与 `SetManual` 共用）在查 PSL 前先把域规约到 canonicalized 形态：`strings.ToLower(strings.Trim(d, "."))`，规约后含非 ASCII 字节的域直接拒绝（提示改用 punycode），再做 `publicsuffix.PublicSuffix(d) == d` 判定。回归线 `internal/ext/cookie_test.go#TestCookieJarPublicSuffixGuardCanonicalForm`。
2. `internal/mcp/tools.go#validateHeader` 直接用 `golang.org/x/net/http/httpguts` 的 `ValidHeaderFieldName/ValidHeaderFieldValue`，不再保留私有副本；Agent 面语义是"严格报错"（与 rpc `buildTaskOpts` 的"宽松丢弃"不同，但裁定同源）。回归线 `tools_out_test.go#TestValidateHeaderMatchesTransport`、`TestCreateTaskHeaderReachesDownloadRequest`。
3. `cmd/XDownload/extload.go#loadExtensions` 用 `ext.ParseManifest` 解析校验 manifest，引擎输出经 `logWriter` 进 `logf`（`xdownload.log`）；author/name 白名单 `validExtID` 留在接线层（引擎不拼路径）。
4. THIRD-PARTY-NOTICES 的权威口径是"`go list -deps ./...` 构建闭包模块集 × 模块缓存根目录 LICENSE*/COPYING* 原文逐字包含"。

## Why
- x/net 的 PSL 规则库按 canonicalized domain 匹配：裸查尾点形态 `github.io.` 返回空规则 → 被当成可注册域放行，`evil.github.io.` 响应 `Domain=github.io.` 即可给全部 `*.github.io.` 宿主种 cookie（R-20261207-008 终审变异实测）；Unicode 形态 IDN 公共后缀（`网络.cn` = `xn--io0a7i.cn`）同样查不到规则。PSL 规则是 A-label，标准库不做 IDNA 转换。
- MCP 的 header 自 R-20261207-008 起真实透传到下载引擎；旧私有校验只拒 CR/LF/NUL，值含 `\x01`/`\x7f` 会让每个请求在 net/http 层整体报错并被 `probe failed` 掩盖——正是 R-20261207-009 批次已经收敛过一次的"各包各留一份 helper 拷贝漂移"。
- NOTICES 首版两处缺陷：go-sdk 一节误嵌 `copyright_test.go` 源码（宽松文件名匹配）；`©`/`é` 被解成"漏/茅"。

## Tried and ruled out
- 手写 punycode 或引入 `x/net/idna` 做 IDNA 转换：手写版是"简化版解析器"；idna 会把 x/text 的 norm/bidi 表再链接一份（二进制 +数百 KB），只为一个罕见边角——改为非 ASCII 域 fail-closed（RFC 6265 domain-attribute 文法本就是 ASCII）。
- 在 Windows PowerShell 5.1 里用 `Get-Content`/`Out-File` 默认编码聚合许可证文本：默认 ANSI(GBK) 解码直接产生乱码；读写字节一律显式 UTF-8（无 BOM），行尾统一 LF。
- 只断言 `err != nil` 的注入拒绝测试：在 PATH 里没有 `echo.exe` 的机器上，绕过黑名单的变异会因"命令不存在"假绿——须断言拒绝来自黑名单（`forbidden character`）。

## Watch out
- 无 race detector（CGO_ENABLED=0）时 `idxhub_lock_test.go` 对"去锁"变异不敏感，它只是占位回归线；热更字段的真防线是"专属 mutex + snapshot"结构与评审。
- `cookies.set(domain:"localhost")` 及内网单标号主机按 PSL `*` 默认规则被拒（Firefox 同款语义），是否为内网场景放行属产品决策。
- `internal/core/segmenter` 的 `TestMultiSourceAggregation`（加速比 ≥1.8x）在全量并行测试下受负载影响会抖（实测全量 1.25x、单独重跑两次通过），判定失败前先单独重跑。
