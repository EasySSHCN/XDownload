# XDownload Mobile 2.0.0-beta 构建发布回执（2026-12-22）

> 执行：beta-build 子代理（LEAD 转 LB 批 beta 分发口径，当日出包）。EVIDENCE 口径同正式发布：本地清单校验 + 线上回读双确认。全程零 git commit/push、真机零操作。

## 1. version.json 切换与构建（PASS）
- mobile/version.json → stage=beta / versionName=2.0.0-beta / versionCode=2000000 / releaseStatus=beta-candidate / candidate=0.2.5 / app=2.0.0 / publicRelease=false。
- check-version：`VERSION result=OK versionName=2.0.0-beta versionCode=2000000`（exit 0）；自测 `SELFTEST result=PASS pass=4 fail=0 total=4`。
- gradle assembleDebug（`gradlew.bat -p mobile/android --no-daemon assembleDebug`）BUILD SUCCESSFUL（1m07s，exit 0），产物 `app/build/outputs/apk/debug/app-debug.apk`（2026-12-22 18:48）另存 **dist/mobile/0.2.5-beta/XDownload-2.0.0-beta-android-arm64.apk**（全新名，零覆盖既有件；注意：同目录曾短暂写入旧包后即被新包同名覆盖，目录为本轮新建，未触碰任何历史产物）。
- aapt 回读：`package: name='cn.xdownload.mobile.dev' versionCode='2000000' versionName='2.0.0-beta'`（dev 包名，与正式包并存不冲突）。
- **so 一致核验（逐字节）**：APK 内 libxdengine.so=`6d492a65122cafa2f5d11cb02a93414a950e5dfcd65c367adb601fb540c4cb29`、libxdhost.so=`4b5a38fa6759474dab26f0f89904d59b21b72aed460e542e1de09a81025f1d2a` 与 jniLibs **MATCH**。（libandroidx.graphics.path.so 为 AndroidX 自带，无 jniLibs 对应，正常。）
- **脱敏复扫（PASS）**：全 APK 扫 `B:\<盘>\`/`<SCRUB_USER>`/`deepseek-harness`/`default-workspace`/`C:\Users`，唯一命中为压缩数据流随机字节伪命中（非路径），**本机路径残留=0**。本次分发为官网直链 + OTA，未执行 desensitize 脚本，以复扫留证为准。

## 2. 签名链与 OTA beta 清单（PASS）
- 受控 keystore `%USERPROFILE%\.android\debug.keystore`（口令临时 env 传入未打印未落盘）临时目录签名 → `apksigner verify`：Verifies，v3=true；**Signer #1 certificate SHA-256 = `77948686fcedac944d9a76e50ede0b8e6a8d54aa9d0771ae9fe269f79792a8d0` == trust beta/android pin 逐字符一致**。
- 实签产物回写 dist（**实签 APK SHA256=`f80256f058551b8f9a051951e331eb0a9ac726de726a39decd826776b391b4cc` size=69512041**；签名前未签版 `2fcd31c3538e1770bf9e0d4154b1c871aedc596203e047e5a8c811a07aa26249` 仅留证）。
- manifest.beta.json 填实值（12 字段 schema v1，channel=beta，url=`https://xdownload.cn/ota/mobile/files/android/XDownload-2.0.0-beta-android-arm64.apk`，certSha256=7794…a8d0，minVersion=1.0.0，rolloutPercent=100）。
- ota-tool sign（Ed25519 私钥 `secrets/keys/manifest-ed25519.private.key` 受控传入，与 `ota/mobile/pubkey.ed25519` 指纹 `fe0efab6…` 配对验证；未打印）→ **manifest.sha256=`fb2c13d27799567b020dc2ab8f3a221d7004caed3bc665f3d5fbf1731abce008` sig.sha256=`ae64c0281113083f5cc643a2a5747b7211ec9e920d93593b0c61e1ca626642c2`**。
- ota-tool verify（parseStrict+trustPin+签验+包体 size/sha256）：`ok=true trustPin{beta/android debug pinned debugOnly=true}` exit 0。**公共 OTA beta 清单首次落盘：ota/mobile/manifest.beta.json + manifest.beta.json.sig**。

## 3. 官网 beta 段部署 + 线上回读（PASS）
- 预案 website-beta-diff-20261222.txt 落地本地 website/download.html（BETASEG-20261222 段：beta 标注 + rel="nofollow noindex" + SHA256 实值 + harmony「待开放」）。
- 远端备份 `download.html.bak-beta-20261222-185315` → scp download.html / manifest.beta.json / .sig / pubkey.ed25519 / 实签 APK（69,512,041B）→ chown www:www + chmod 644（目录 755）。
- **线上回读五要素（2026-12-22 19:1x 实测）**：
  1. `https://xdownload.cn/download.html` HTTP 200，BETASEG-20261222 / nofollow noindex / SHA256 段全命中；
  2. `https://xdownload.cn/ota/mobile/manifest.beta.json` HTTP 200（channel=beta）；
  3. `manifest.beta.json.sig` HTTP 200（89B）；
  4. APK Range 0-1023 → **HTTP 206**；
  5. sha 一致：远端 APK sha256sum=`f80256f0…b4cc`、线上 manifest 下载后 sha=`fb2c13d2…e008` 与本地逐字符一致；且以**线上 manifest+sig** 通过 ota-tool verify（签验+trustPin，exit 0）。
- download.html sha256=`ab8026eda91e1995abf074b02b826e2689a92fef7309db214b55fe9f84492948`（本地=线上部署源）。

## 4. O1-O7 观测启动（PASS）
- beta-obs-init.ps1 执行成功（幂等不覆盖），`mobile/docs/p2/beta-obs/` 7 目录 + 7 record + INDEX.md 共 8 文件在位。
- INDEX.md 已追加 **LB 手机侧换装提示**：直接安装官网 beta 直链 APK（2.0.0-beta / cn.xdownload.mobile.dev，与正式包并存、覆盖安装不冲突、数据为全新独立态）；报障按 O1-O7 归档。

## 5. 红线遵守
- 零 git commit/push；真机零操作；除 xdownload.cn 部署外零外发；未触碰 coord/；失败即停未触发（全步骤 PASS）。
- NOT_RUN：internal/rpc go test（本机无 gcc，与 beta 无关）；beta/harmony 证书 pin 仍 pending（保持 fail-closed）。

## 产物哈希速查
| 产物 | SHA256 | size |
|---|---|---|
| dist/mobile/0.2.5-beta/XDownload-2.0.0-beta-android-arm64.apk（实签） | f80256f058551b8f9a051951e331eb0a9ac726de726a39decd826776b391b4cc | 69,512,041 |
| ota/mobile/manifest.beta.json | fb2c13d27799567b020dc2ab8f3a221d7004caed3bc665f3d5fbf1731abce008 | 684 |
| ota/mobile/manifest.beta.json.sig | ae64c0281113083f5cc643a2a5747b7211ec9e920d93593b0c61e1ca626642c2 | 89 |
| website/download.html | ab8026eda91e1995abf074b02b826e2689a92fef7309db214b55fe9f84492948 | — |
| 签名证书 DER（=trust beta/android pin） | 77948686fcedac944d9a76e50ede0b8e6a8d54aa9d0771ae9fe269f79792a8d0 | — |
