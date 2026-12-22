# Harmony R1 壳配对页 debug prefill（PAIR-PREFILL-20261222）

前置证据：`mobile/docs/p4/e2e-ch-b-20261222/confirm.md` P1=FAIL——配对页 TextInput 被
键盘漂移 / BACK 退出 / 通知栏抢占三重干扰，UI 自动化无法稳定提交。绕开方案 = want 参数预填。

## 注入参数名表（aa start --ps <name> <value>）

| 参数 | 说明 |
|---|---|
| `xdPairHost` | 网关主机/IP（缺失或空 → prefill 不生效） |
| `xdPairPort` | 网关端口（裸 host 时拼 `http://host:port`，LAN debug 网关为 http） |
| `xdPairToken` | rpc-token（**错值原样透传** → /gw/pair 401 → 配对页错误横幅，供 401 路径取证） |
| `xdPairAutoSubmit` | `1`/`true` → 预填后自动触发「保存并进入」提交（等价 saveAndEnter）；缺失/`0` 只预填 |

口径：调试壳 **无条件启用**（不区分 debug/release 构建，如实标注）；无参数时零副作用。
实现：`harmony/entry/src/main/ets/common/pairprefill.ets`（parsePairPrefill/buildPairPrefillUrl 纯函数）
→ `EntryAbility` onCreate/onNewWant → AppStorage → `pages/Index.ets` drainPairPrefill（仅配置态生效）。
单测：`node harmony/scripts/test-gwproto.cjs` +3 项（21/21 PASS exit 0）；gatewaybridge 16/16 未受影响。

## 窗二用法（aa start 示例）

```
hdc shell aa start -b cn.xdownload.mobile -a EntryAbility \
  --ps xdPairHost <LAN_HOST> --ps xdPairPort 22445 \
  --ps xdPairToken <TEST_TOKEN> --ps xdPairAutoSubmit 1
# 401 路径：--ps xdPairToken wrong-token（其余同上）
```

## 产物证据

- HAP：`harmony/build/harmony/XDownload-2.0.0-harmony-debug-20261222-215510.hap`
  SHA256 `1f7f530ff781b6c033feb92528a04ac39a8be235d07abf19278fa45d779f31c1` size=576908
- 构建链：`harmony/scripts/build-hap.ps1` → hvigor assembleHap debug，BUILD SUCCESSFUL exit 0（新名零覆盖，SHA256SUMS.txt 已追加）
