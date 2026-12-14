---
title: "蓝奏云 lanzou-pan 扩展：真实协议形态与 acw_sc__v2 挑战可纯 HTTP 求解"
author: DSH
date: 2026-12-08
branch: main
id: l-c00cba8d
scope: repo
status: active
src: agent
touches:
  - cmd/XDownload/extload.go
---

## Decided
`examples/exts/lanzou-pan/index.js` 的解析链以 2026-12-08 真实站点逐跳抓包为准（终审 2026-12-08）：
- 分享页首个响应是阿里云 WAF 的 `acw_sc__v2` JS 挑战页（`var arg1='<40hex>'` + 混淆脚本）。它是纯字符串运算：`q[z]=arg1[m[z]-1]`（页面比较式 `m[z]==x+0x1` 为 1 基，旧式 `m[z]==x` 为 0 基），`v = hex(q) XOR hex(key)`；密钥是页面上以 javascript-obfuscator 自定义字母表（`abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/=`）base64 编码的 40 位十六进制字面量。把 `acw_sc__v2=v` 写进扩展私有 jar（`domain=挑战页主机`），与响应下发的 `acw_tc` 配对即可过闸，**不需要浏览器**。
- ajax 端点以签名页自己的 `url : '/ajaxfiles.php?file=N'` 声明为准；未声明则回退 `/ajaxm.php?file=<fid>`（分享页 `var fid` 或 `file=`）。两个端点名在真站点等价可用。
- POST body 取页面 `data` 声明：`action=downprocess&websignkey=<ajaxdata>&signs=<ajaxdata>&sign=<wp_sign>&websign=&kd=1&ves=1`；实测服务端只校验 `sign`（四种 body 变体全部 `zt=1`）。
- 真实分享页形态：`<title>NAME - 蓝奏云`、`<meta name="description" content="文件大小：273.8 K…">`、`<span class="p7">文件大小：</span>273.8 K<br>`、`var fid = N;`、`<iframe class="ifr2" src="/fn?…">`。

## Tried and ruled out
- "挑战是硬边界、需浏览器渲染"（R-015 实施报告原结论）：被实测推翻。
- 端点正则只认 `ajaxm\.php\?file=\d+`、不中则盲打无 file 参数的 `/ajaxm.php`：真站点签名页声明的是 `ajaxfiles.php`，会落到盲打分支。
- 把真实挑战页的置换表用于合成 0 基页：表里 `0x28(=40)` 只在 1 基下合法，0 基会越界。

## Watch out
- 下载节点主机（`developer*.lanrar.com`、`*.dmpdmp.com`）对直链有**自己的**同款挑战；下载引擎不经扩展私有 jar（`ext.ResourceFile` 只有 URL/Name/Size），且 `onResolve` 钩子尚未接线到 scheduler（`cmd/XDownload/extload.go` 只装载）——扩展目前只能保证"解析出真实直链"。
- golden 样本 `examples/exts/lanzou-pan/testdata/acw_challenge_real.html` 是真实 WAF 挑战页；Go 侧参考实现 `acwReference` 用两组真实 (arg1 → cookie) 对钉死，改求解逻辑先跑它。
- 对真站点做实验每次取新签名、别高频打；`LANZOU_SMOKE_URL` 门控冒烟现为"解析失败即 FAIL"。
