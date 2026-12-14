---
title: "本地文件 URI 必须三斜杠 file:///（url.URL 直填盘符路径会丢盘符）"
author: DSH
date: 2026-12-07
branch: main
id: l-46347fa1
scope: repo
status: active
src: agent
---

## Decided
凡是把本地 `.m3u8`/`.torrent` 路径转成 URL 交给下载核心，必须生成 RFC 8089 三斜杠形态 `file:///C:/x`：`slash := filepath.ToSlash(abs); if !strings.HasPrefix(slash, "/") { slash = "/" + slash }; (&url.URL{Scheme:"file", Path: slash}).String()`。已按此修复 `cmd/xd-tools/cli.go#normalizeAddURI`（R-20261207 终审）。

## Tried and ruled out
`&url.URL{Scheme:"file", Path: filepath.ToSlash(abs)}`（不带前导斜杠）——输出 `file://C:/x`，服务端 `url.Parse` 回读后 `Host="C:"`、`Path="/x"`，而 `internal/core/hls/engine.go#fetchBytes` 只读 `u.Path`，于是去盘根找文件，必败（`open \Users\…\pl.m3u8: The system cannot find the path specified`，经真实 rpc.Server + HLS 引擎变异验证）。含空格/中文路径交给 `String()` 做 percent-escape，不要手拼。

## Watch out
`cmd/XDownload/cli.go:314` 仍是旧的两斜杠写法（另一批次的未提交文件，终审未改）——主程序 `XDownload add <本地.m3u8>` 同源缺陷，修的时候照上面写法同步。回归线：`cmd/xd-tools/integration_test.go#TestRPCAddLocalPlaylistIntegration`、`cli_test.go#TestNormalizeAddURILocalFile`。
