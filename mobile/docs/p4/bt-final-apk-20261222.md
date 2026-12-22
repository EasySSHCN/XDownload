# P4-BT 最终验证 APK（统一重建，2026-12-22）

> 子代理：apk-final。产物目录 `mobile/android/build/p4-bt-final-20261222/`（全新名，未动任何既有 APK）。

## 产物

- APK：`xdownload-mobile-p4-bt-final-20261222-debug.apk`
- SHA256：`C48860302C32E455731905D74B680F3201ADC5C0CE9619440DB31706D04F2853`
- 构建命令：`.\gradlew.bat :app:assembleDebug :app:testDebugUnitTest --offline`（BUILD SUCCESSFUL，exit 0）

## 编入改动（bt-findings-20261222 两修复）

1. retry 路由：`TasksViewModel.retryTaskAction()` 发 `TaskAction.RETRY`（wire="retry"，v2 路由，TasksViewModel.kt:152/96）。
2. 保存目录去重：`saveDirDisplay(relPath,name)` 纯函数（TasksReducer.kt:139），TaskDetailScreen.kt:360 改用，消除 "download.btdownload.bt"。

## so 一致性核验（APK 内 vs jniLibs 逐字节）

- libxdengine.so：28937288 B，sha `457005B7B2FE38DBBFB8DF9B3A93CC84332B8A84C89C4F6E0E811FA97A06E31D`（BT 管理器注入版，Go 未动）— MATCH
- libxdhost.so：254848 B，sha `4B5A38FA6759474DAB26F0F89904D59B21B72AED460E542E1DE09A81025F1D2A` — MATCH

## 验证

- 单测：**147 tests / 0 failures / 0 errors**（基线 141 + BtR3FindingsTest 6 用例，XML 汇总实测）。
- 监听约束：无新增 127.0.0.1 绑定面（未动监听类代码）。
- 环境：无 go/gradle 冲突构建进程；全程零外发网络（--offline）；未 commit/push、未真机、未碰 website/coord。
