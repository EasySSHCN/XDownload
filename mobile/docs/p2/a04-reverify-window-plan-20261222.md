# A-04 复验执行单（真机窗用，2026-12-22 定稿）

> 用途：Beta Gate-1 判据①「P1 DEFERRED 清零」中的 A-04（P1 criteria §3 A-04 / §5 / §5.1）复验。
> 结论：**纯代码/单测不可完成**——延期子项全部依赖真实设备/API 差异（API29/30/33/35、API35 dataSync 超时、FGS 后台、权限撤销），须真机窗。本单不改代码，窗内只执行与取证。
> LEAD 批窗请求：CH-A（Android 多 API 设备；若仅 API31 可用，则 API29/30/33/35 与 API35 dataSync 子项按设备在库情况单列）。产物：仓库内脚本 `mobile/tools/a04-reverify-criteria.ps1`（SHA 见文末，窗口外写死）。

## 1. 复验范围（对应 criteria §5.1 A-04 行，逐条）

| # | 子项 | 设备/API 前提 | 取证 |
|---|---|---|---|
| A04-1 | API29/30/33/35 MediaStore 差异（插入/IS_PENDING/pending 可见性/同名/RE validate） | 各 API 级设备或兼容模式模拟 | 每级 `pm dump mediastore`+插入探测 JSON |
| A04-2 | API35 `dataSync` FGS 6h/24h 限额与 `onTimeout` 回调 | API35+ 设备，targetSdk35，长跑 | timeout 触发时刻 logcat + 服务状态 |
| A04-3 | 开机自启/FGS 后台启动限制 | 重启 + 冷后台启动 | boot 探针 logcat + 后台启动结果 |
| A04-4 | 旧 URI（重启后）续写/续传 | force-stop→重启→resume | resume 探针 result.json |
| A04-5 | 权限撤销（写存储/SAF 持久授权撤销） | 设置页手动撤销 + 复操作 | SecurityException→-2 映射 logcat |

## 2. 执行步骤（窗内，脚本一键）

1. `coord_apply CH-A`（预计 45min）→ LB 解锁设备 → `adb -s <SERIAL> shell getprop ro.build.version.sdk` 记录 API 级。
2. 安装 dev 探针包（`cn.xdownload.mobile.dev`，BuildConfig.DEBUG 守卫）。
3. 依序跑 A04-1..A04-5 探针（脚本逐步落 JSON + logcat 分段），任何一步前台断言 `mCurrentFocus=cn.xdownload.mobile.dev` 不符即中止。
4. 收尾按项目收尾规范：force-stop→HOME→`pm clear`→`adb uninstall cn.xdownload.mobile.dev`（测试包必须卸载）→ 真机仅留正式 `cn.xdownload.mobile`。
5. 立即 `coord_release` + 台账释放行。

## 3. 判据脚本

`mobile/tools/a04-reverify-criteria.ps1 -Serial <SERIAL>`（窗口外写死，SelfTest 内嵌）：
- 逐步产出 `result.json`（字段：`api_level`、每子项 `pass/fail/not_run` + 原始证据文件名）；
- A04-1：对每 API 级断言 MediaStore 插入/`IS_PENDING=0` 发布/同名 `(1)` 序列与 P1 1230 基线一致；
- A04-2：仅 API≥35 运行；记录 `onTimeout` 触发（logcat `onTimeout`/`FgsTimeout`）；API<35 → `not_run(api_level)`；
- A04-4：resume 探针断言 `result=ok` 且续传 Range 起点 >0；
- A04-5：撤销后 `openWrite` 返回 -2（映射 E_STORAGE_PERMISSION）；
- 退出码 0 = 全部 PASS 或显式 not_run(设备前提)；非 0 = FAIL 清单。

## 4. 通过口径

- 5 子项全 PASS → A-04 改判 PASS（P1 DEFERRED 清零）。
- 部分设备在库缺失（如无 API29/30/33/35）→ 该子项保持 DEFERRED 并单列（LEAD 书面口径），不得改 PASS。
- 脚本 SelfTest：`-SelfTest` 构造离线桩验证 JSON schema/判分（零设备零网络）。

## 5. 定稿登记

- 脚本：`mobile/tools/a04-reverify-criteria.ps1` SHA256 = `D0A4F85C5B9CA85173178984D7F6875E71B38A47D3B48F69D8A574E61CF41565`；SelfTest 4/4 OK（2026-12-22，all-pass / api31-timeout-notrun / fail-perm-code / missing-probe-notrun）。窗内探针分支（执行单 §2）待 LEAD 批窗后按设备实况实现，判据函数 `Test-A04Criteria` 已冻结，不得窗内改判据。
