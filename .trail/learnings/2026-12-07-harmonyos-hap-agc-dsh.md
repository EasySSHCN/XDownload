---
title: "HarmonyOS HAP 签名形态:AGC 发布证书,文案准确勿改"
author: DSH
date: 2026-12-07
branch: main
id: l-22f07a03
scope: repo
status: active
src: agent
touches:
  - scripts/release-log.md
---

## Decided
官网 download.html 的 HarmonyOS HAP 卡片文案"AGC 发布证书正式签名"经 2026-12-07 实锤核查为**准确**,保持不改:
- harmony/entry/build/default/outputs/default/entry-default-signed.hap 与服务器 /www/wwwroot/xdownload.cn/downloads/harmony/XDownload-1.3.1-harmony.hap 内嵌签名 profile 均为 `"app-distribution-type":"app_gallery"`(AGC 发布证书),且 profile uuid 相同(91ec6b49-0b02-4aae-aa42-2a085555733e)。
- 与 harmony/build-profile.json5 互证:products.default 绑定 signingConfig "release"(D:/harmony-key/XDownload-releaseRelease.p7b + XDownload.cer)。

## Watch out
- `entry-default-signed.hap` 中的 **default 是产品名(products.default),不是签名类型**——勿再据文件名误判为调试签名;判定签名形态看 hap 内嵌 profile 的 app-distribution-type 字段。
- HAP 签名块不在 zip 条目里(签名追加在 zip 之后的自定义段),zip 枚举看不到 META-INF 签名属正常。
- Android 卡"调试签名构建"对应 app-debug.apk(debug keystore),文案准确;Agent 卡"附 x86_64 模拟器包,见 SHA256SUMS.txt"在 SHA256SUMS.txt 含 agent 六包后成立(2026-12-07 补齐)。
