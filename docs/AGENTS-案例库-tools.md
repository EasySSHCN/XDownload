# AGENTS-案例库-tools（索引）

> 方法论案例库（tools 口径）。每条为可复用规则，附来源窗指针；新增条目只追加，不改既有条目。

## 条目索引

- 1. BT/E2E 真机联调七窗方法论（2026-12-22/23 固化）→ 见下 §1

---

## §1 BT/E2E 真机联调七窗方法论

> 背景：mobile/docs/p4/ 下 BT 端到端 + 网关 RPC 数据面七窗迭代（bt-e2e → bt-diag/diag2/diag3 → bt-v/bt-v2 → e2e/e2e2，配套 bt-regress/hs-adapter/bt-probe-fix/v2-route/gw-wire/gw-rpc/gwrun-fix 等离线修复棒），2026-12-22 至 2026-12-23 完成首条真机 BT 下载闭环（BT-END=PASS）。固化为八条核心规则，供后续真机联调直接套用。

### ① 载体声明规矩（断言跑哪个包必须 brief 写明）
- 每个真机窗的执行单/brief 必须显式写明被测包名与载体（正式包 `cn.xdownload.mobile` 只 pm clear / dev 测试包 `cn.xdownload.mobile.dev` 装入、收尾必卸载），装前核对 APK/HAP SHA256。
- 来源：`mobile/docs/p4/bt-e2e-ch-a-20261222/confirm.md`（dev 包装前 SHA 核对、收尾 uninstall 留证）、`mobile/docs/p4/bt-v2-ch-a-20261222/confirm.md`（J5 收尾：dev 包 uninstall Success、pm list 仅剩正式包）。

### ② PC 生产腿必须与设备 so 同 commit 构建对齐（旧构建掩盖回归）
- PC 复现/单测腿（xdengine-adapter、生产构造器 NewManagerWithUpload）必须与真机内嵌 libxdengine.so 同源构建并互留哈希（so/APK/jniLibs 三方逐字节一致核验）；旧构建跑出的 PASS 会被当成生产腿健康，掩盖真机回归。
- 反例实证：bt-regress 前的「引擎拨号链路健康」结论曾基于错配的旧 seedbox/旧 magnet；修复后同源构建 PC 腿 4 秒 completed 才与真机窗一致。
- 来源：`mobile/docs/p4/bt-regress-20261222.md`（教训1「同源构建口径」+ 产物哈希段）、`mobile/docs/p4/hs-adapter-20261222.md`（复现结论段：生产构造器腿回归 TestBTProductionManagerLegViaFacade）。

### ③ 测试 fixture 三连 bug 教训（工具件与产品分开定性）
- xd-seedbox（测试工具件）连环三缺陷：size 计算优先级 bug（默认 2MB 永远卡不到 SEEDBOX_READY）、`-dataDir` 缺省临时目录与 payload 分离（VerifyData 全 piece correct=false 假种源）、READY 只证进程活不证数据可服务（已把校验完成纳入 READY 语义）。排查时必须先把「被测产品」与「fixture 工具件」分开定性——真机「零拨号」是 fixture 拒连造成的假阴性链，引擎本身无回归。
- 来源：`mobile/docs/p4/bt-regress-20261222.md`（回归根因/修法/教训三段）、`mobile/docs/p4/hs-adapter-20261222.md`（工具层真 bug 定位段）。

### ④ 单目短窗（一次窗只回答一个问题）
- 每个真机窗判据收敛到单一主问题（如 diag 窗只答「监听为何未建立」，bt-v2 窗只答「BT 拨号+落盘闭环」），不符判据即停收尾、不占窗试错；J3 未达判据但无否证时如实 PARTIAL，不判 FAIL。
- 来源：`mobile/docs/p4/bt-diag-ch-a-20261222/confirm.md`（20min 窗、R2 结论不改码归修复棒）、`mobile/docs/p4/bt-v2-ch-a-20261222/confirm.md`（J3=PARTIAL 如实口径）、`mobile/docs/p4/bt-e2e-ch-a-20261222/confirm.md`（判据外零试错，异常即停收尾）。

### ⑤ diag 落盘诊断件先行（盲试 < 10min 证据窗）
- 上真机窗之前先把诊断钩子（bt-diag.log 落盘、`-debug-handshake` 握手透写 stderr、netstat 定时采样）准备好再开窗；diag 证据缺失本身即核心证据（diag 钩子未触发 ⇒ 引擎走错构造器，直接定位 loopback flag 根因），可把盲试压缩到 10 分钟级证据窗。
- 来源：`mobile/docs/p4/bt-diag-ch-a-20261222/confirm.md`（产物段「diag 缺失本身即本窗核心证据」）、`mobile/docs/p4/hs-adapter-20261222.md`（`-debug-handshake` 判据约定）、`mobile/docs/p4/bt-v2-ch-a-20261222/confirm.md`（seedbox-keylog 握手留证闭环 J1）。

### ⑥ UI 自动化干扰绕开 = want prefill 注入
- 首窗 UI 自动化被键盘坐标漂移/BACK 退出/通知栏与微信通知三重干扰（P1 未闭环、主链代码无否证）——绕开方案不是打磨坐标脚本，而是改壳支持 want 参数预填（`--ps xdPairHost/xdPairPort/xdPairToken/xdPairAutoSubmit`），自动提交，无参数零副作用；单测 21/21。
- 来源：`mobile/docs/p4/e2e-ch-b-20261222/confirm.md`（P1 三重干扰现象记录）、`mobile/docs/p4/pair-prefill-20261222.md`（注入参数名表 + 前置证据链）、`mobile/docs/p4/e2e2-ch-b-20261222/confirm.md`（prefill 生效实证）。

### ⑦ 排队期离线四件套（执行单固化 / 预启动脚本 / 端口方案落档 / runner 固化）
- 通道排队期不空转，离线完成四件：①下窗执行单逐步固化到文档（e2e3-window-plan：阶段 A/B 每步命令+判据+证据文件名）；②PC 侧预启动脚本（`mobile/tools/e2e3-pc-pre.ps1 -Stage pair` 生成 token 落档）；③端口方案落档收口（22445-22447 防火墙拦截教训 → 统一 22345 TCP+UDP，写入执行单头部，不再逐窗申请）；④网关 runner 固化（tmp/gwrun2 迁移为持久 `mobile/tools/gwrun/gwrun2.exe`，go vet + 401/200 冒烟 + 停止后监听清零）。
- 来源：`mobile/docs/p4/e2e3-window-plan-20261223.md`（基线/端口方案/清理清单三段）、`mobile/docs/p4/e2e2-ch-b-20261222/confirm.md`（防火墙环境阻塞根因定位）、`mobile/docs/p4/gwrun-fix-20261223.md`（迁移/构建/冒烟全段）。

### ⑧ 监听口径分类（mock=127.0.0.1 / 工具件 LAN=设计内需 LB 一次允许）
- 排障/单测/自测监听一律 127.0.0.1 回环（gw-rpc 默认只绑回环、BT 回环 + NoDHT 零外呼）。
- fixture 工具件（xd-seedbox/gateway runner）监听 PC LAN `<LAN_HOST>:22345` 属设计内（手机需入站可达），但每窗须有 LB 一次明确允许的例外口径记录（BT seedbox LAN 例外），未批的 LAN 端口（22445-22447）被防火墙拦截即按纪律停窗。
- 来源：`mobile/docs/p4/gw-rpc-20261222.md`（安全段：默认只绑 127.0.0.1）、`mobile/docs/p4/hs-adapter-20261222.md`（红线遵守段：监听一律 127.0.0.1）、`mobile/docs/p4/bt-v2-ch-a-20261222/confirm.md`（「<LAN_HOST> 手机侧连接红线例外仅 BT seedbox LAN」）、`mobile/docs/p4/e2e2-ch-b-20261222/confirm.md`（未批端口拦截即停收口）。
