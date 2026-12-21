# R007 spike evidence（M1-1 / M1-2 编译层）

- 2026-12-13 执行：子代理 `r007-spike`｜范围：**只验「能不能编出 .so」**；未发布、未动真机（禁 adb/hdc）、未联网。
- NDK：`C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\native`；`oh-uni-package.json` → **apiVersion=26** / version=26.0.1.130 / platformVersion=26.0.1。
- 另一处 `...\sdk\default\hms\native` 存在，但**无 llvm、无 oh-uni-package.json**，不能作编译工具链（仅 sysroot/sysroot_lite）。
- 编译器 `native\llvm\bin\clang.exe` = OHOS (dev) clang 15.0.4；sysroot `native\sysroot`（含 aarch64-linux-ohos）；Go go1.26.11 windows/amd64。

## 结论三态

| 步骤 | 结果 |
|---|---|
| M1-1 Go c-shared `libhello.so` | **PASS**（exit=0） |
| M1-2 最小 NAPI `libxdnapi.so` | **PASS**（exit=0） |
| **SPIKE-COMPILE** | **PASS** — 仅代表「能编」，**不代表能跑** |

## 命令（exit 与 stdout/stderr 原文见 `build-libhello.log` / `build-libxdnapi.log`）

```
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC="<ndk>/llvm/bin/clang.exe --target=aarch64-linux-ohos --sysroot=<ndk>/sysroot" CGO_LDFLAGS="-fuse-ld=lld" go build -buildmode=c-shared -o libhello.so .
clang++ --target=aarch64-linux-ohos --sysroot=<ndk>/sysroot -fPIC -shared -o libxdnapi.so xdnapi.cpp
```

踩坑（已绕过，均为环境层）：①`Set-Content -Encoding utf8` 写出 BOM，go 报 `unexpected input character '\ufeff'`；②CC 含空格路径时 go 拆分 CC，需用 8.3 短路径 `C:\PROGRA~1\Huawei\DEVECO~1\sdk\default\OPENHA~1\native`。

## 产物（本目录，sha256 见 `SHA256.txt`）

| 文件 | size | sha256 |
|---|---|---|
| `libhello.so` | 3,378,424 | `F82A0D3BCDF0F4C595711B3EE9009DE1079A7B16AD446917C2CE4894B808D5C5` |
| `libxdnapi.so` | 13,320 | `C48B5F051A312DFA35960109BC0B4574DA68203617FDEBB1DED29F53334D5566` |

- `libhello.so`：ELF64 / AArch64 / DYN；`NEEDED=libc.so`；`llvm-nm -D` 见 `T XdHello` / `T XdAdd`（详见 `verify-libhello.txt`）。
- `libxdnapi.so`：ELF64 / AArch64 / DYN；`NEEDED=libc++_shared.so, libc.so`；`napi_module_register`/`napi_define_properties`/`napi_create_string_utf8` 保持 UND（由宿主 runtime 提供）。
- 两次重编 size/sha256 完全一致（可复算）。附加探测见 `probe-notes.txt`：`-lace_napi` **失败**（sysroot 实为 `libace_napi.z.so`，须写 `-l:libace_napi.z.so`）；加 `-static-libstdc++` 可消除 `libc++_shared.so` 依赖。

## 未验证项（不得当作已结论）

1. **运行期（沙箱 seccomp / TLS / DNS / BT UDP）未验证**——本 spike 只做静态产物核验，`.so` 从未在 OHOS 上加载。
2. M1-3（HAP 装包 + `dlopen` + `ping()` 返 `pong`）、M1-4（runtime 探针：建线程/时钟/getrandom/DNS/epoll）**均未做**，需 CH-B 真机窗口。
3. 未验 `libc.so` 桩之外的真实 OHOS libc 符号解析（设计稿 §2.1 的 47 个 UND 说法本轮未逐条复核）。
4. 未验 ArkTS `import libxd from 'libxdengine.so'` 的 d.ts / oh-package 写法；未验 HAP 内 `libs/arm64-v8a/` 的 `libc++_shared.so` 配套问题。
