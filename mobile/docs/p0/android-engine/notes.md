# P0 W-02 Android `:engine` 最小闭环 · 主机侧产物指针

- 日期：2026-12-19 ｜ 子代理：android-engine ｜ 状态：主机侧构建 PASS，运行期 UNVERIFIED（未开真机/模拟器，未执行 adb 设备命令）。
- 独立工程：`mobile/spike/android-engine/`（applicationId `cn.xdownload.spike.android`，minSdk 29，compileSdk 35，arm64-v8a）。
- 验证 APK：`mobile/spike/android-engine/build/apk/XDownload-Spike-AndroidEngine-debug.apk`（3,640,455 B，SHA-256 `3F2A4AC60591965AB5069F829E064042A58D5BEED23C10162A658D1EFDC119EA`）。
- 同批产物与哈希：`mobile/spike/android-engine/build/SHA256SUMS.txt`；符号检查：`mobile/docs/p0/android-engine/symbols.txt`（`xd_*` 7 个全部导出）。
- 构建命令/退出码/工具链/判据对照/已知限制/CH-A 执行单：`mobile/spike/android-engine/README.md`。
- 设备脚本草案（仅编写未执行）：`mobile/spike/android-engine/run-device-test.ps1`。
- 待补：`run.log`、`events.jsonl`、APK 归档到 `dist/p0/android/`（需 CH-A 窗口获批后执行并产出；判据见 README §8）。
