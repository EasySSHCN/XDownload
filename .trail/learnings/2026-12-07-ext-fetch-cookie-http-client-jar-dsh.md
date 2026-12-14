---
title: ext fetch 的 cookie 携带/回写必须走 http.Client.Jar（逐跳），禁止手工首跳携带+仅终响应回写
author: DSH
date: 2026-12-07
branch: main
id: l-4a294ca1
scope: repo
status: active
src: agent
touches:
  - "internal/ext/storage.go#atomicWriteJSON"
---

## Decided
`internal/ext/fetch.go` 的 `jsFetch` 把扩展私有的 `CookieStore`（`internal/ext/cookiejar.go`）挂到 `http.Client.Jar`，cookie 的携带与 Set-Cookie 回写全部交给 net/http 的重定向机制：重定向链**每一跳**请求前按该跳域/路径取 cookie，每一跳响应（含 302 等中间跳）的 Set-Cookie 都回写 jar。Set-Cookie 解析复用标准库 `http.ParseSetCookie`，jar 只做作用域裁定（外域拒绝 / Secure 仅 https / Max-Age 优先于 Expires）。`CookieStore.saveLocked` 与 `Storage.saveLocked` 共用 `atomicWriteJSON`。

为什么：登录 POST 302 + Set-Cookie 是最常见的登录态下发形态。R-20261207-010 初版是手工"首跳 `AddCookie` + 读完后仅对最终响应 `HandleResponse`"，302 上的会话 cookie 直接丢失、重定向跳请求也不带新下发 cookie，而 fetch 没有 `redirect:"manual"`，扩展无从规避——属功能缺陷而非可接受的简化（R-20261207-009/010 批次终审修正）。

## Tried and ruled out
- 手工首跳携带 + 终响应回写：`TestFetchCookieSurvivesRedirectHop` 在该实现下失败（`home = home:` 无 cookie），已弃用。
- 在 `CheckRedirect` 里补中间跳回写并重建 Cookie 头：能修持久化但与 net/http 头拷贝/敏感头跨域剥离逻辑纠缠，不如直接用 Jar。
- 手写"简化版" Set-Cookie 解析器：引号值不解包、非法 cookie 名放行、Max-Age/Expires 谁后写谁赢——改用标准库。

## Watch out
- `CookieJar.SetCookies` 无返回值：持久化是 best-effort，失败记在 `saveErr`，由 `jsFetch` 经 `takeSaveError()` 取走上报日志。
- 未建模项（列为后续，勿当成已有）：public suffix 校验（`evil.github.io` 可为 `github.io` 种 cookie）、"非 https 响应不得覆盖 Secure cookie"、`HttpOnly/SameSite`、凭据文件权限（沿用仓库 0644）与加密（建议 DPAPI，见 docs/dev/R-20261207-010-实施报告.md 第四节 5）。
- 回归用例：`internal/ext/cookie_test.go` 的 `TestCookieJarStdlibSemantics` / `TestManualCookieExpiryGetAndIPv6`，`internal/ext/fetch_test.go` 的 `TestFetchCookieSurvivesRedirectHop`。
