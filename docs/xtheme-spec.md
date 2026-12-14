# `.xtheme` 皮肤包规范 v1（H-75 规范 / H-76 安装入口）

> 实现：`internal/ui/xtheme`（`ParseThemeJSON` 纯函数 + `Install/List/Remove`）。桌面 WebUI、Android、HarmonyOS 共用同一格式。
> 安全边界：包内脚本/二进制**一律不执行**；`theme.json` 与 zip 条目里的路径**一律不信任**；不触碰 `web/dist` 产物。

## 1. 容器格式

- 单一 zip（建议扩展名 `.xtheme`；安装器按 zip 内容解析，不看扩展名）。
- 根目录必须含 `theme.json`；`assets/` 与它同级。`sub/theme.json` 不算根文件。
- zip 内路径禁止：绝对路径（`/x`、`C:/x`）、任何 `..` 段、符号链接、反斜杠分隔（`\` 会被规范化后同样受限于上述规则）。
- `theme.json` 与 `assets/` 之外的条目**一律忽略**；其中可执行文件（`.exe/.dll/.ps1/.bat/.cmd/.sh/.js/.vbs/.hta/.msi/.jar/.py/.so` 等）**忽略并告警**，绝不落盘。
- 皮肤包**不能**自带 `override.css`：该文件由安装器按 tokens 生成（见 §5），避免任意 CSS 注入。

## 2. `theme.json`

```json
{"schemaVersion":1,"id":"aurora","name":{"zh-CN":"极光","zh-TW":"極光","en":"Aurora","ko":"오로라"},
 "author":"","version":"1.0.0","minAppVersion":"1.4.0","tokens":{"--xd-primary":"#8b5cf6"},
 "assets":["bg.png"]}
```

- `schemaVersion` 必须为 `1`；顶层未知字段→拒绝（schema 演进前保持严格）。
- `id`：`^[a-z0-9-]{2,32}$`，且不得为 `default`（内置主题保留名）。
- `name`：四个语言键均可省略，但 `zh-CN` 与 `en` 必须非空；每项 ≤64 字符。
- `version` / `minAppVersion`：`x.y.z`（三段非负整数，不接受 `v` 前缀与预发布后缀）。
- `tokens`：1–64 个键值，键∈§3 白名单，值∈§4 语法。
- `assets`：0–20 项，仅平铺文件名（`assets/` 下不再分层）。

## 3. token 白名单（13 键，2026-12-13 实测抄自 `web/dist/app.css`）

来源 = `app.css` 的 `:root` token 区：浅色块 [`app.css:3-16`](../web/dist/app.css)、暗色块 [`app.css:19-32`](../web/dist/app.css)。与《XDownload手机版UI设计方案》§4.1 全表一致。

| # | token | app.css 行 | 浅色 | 暗色 |
|---|---|---|---|---|
| 1 | `--xd-primary` | 3 / 19 | `#8b5cf6` | `#8b5cf6` |
| 2 | `--xd-accent` | 4 / 20 | `#22c55e` | `#22c55e` |
| 3 | `--xd-bg` | 5 / 21 | `#f6f7f9` | `#0f1115` |
| 4 | `--xd-surface` | 6 / 22 | `#ffffff` | `#171a20` |
| 5 | `--xd-text` | 7 / 23 | `#1c1e21` | `#e5e7eb` |
| 6 | `--xd-muted` | 8 / 24 | `#6b7280` | `#9ca3af` |
| 7 | `--xd-radius` | 9 / 25 | `8px` | `8px` |
| 8 | `--xd-density` | 10 / 26 | `1` | `1` |
| 9 | `--bd-soft` | 12 / 28 | `rgba(0,0,0,.08)` | `rgba(255,255,255,.08)` |
| 10 | `--xd-row-divider` | 13 / 29 | `rgba(0,0,0,.14)` | `rgba(255,255,255,.16)` |
| 11 | `--bd` | 14 / 30 | `rgba(0,0,0,.18)` | `rgba(255,255,255,.18)` |
| 12 | `--hover` | 15 / 31 | `rgba(0,0,0,.06)` | `rgba(255,255,255,.10)` |
| 13 | `--active-bg` | 16 / 32 | `rgba(37,99,235,.14)` | `rgba(139,92,246,.22)` |

- **不在白名单**：手机端扩展 token `--m-*`（`app.css:706-719`，见设计方案 §4.2）——按 §4.3「皮肤包只允许覆盖基础 token」，`--m-*` 只接受内置派生，皮肤包声明即拒绝（不引入新色相）。
- `--xd-radius` / `--xd-density` 是非色值键：白名单收录仅为键集完整，值为长度/数值字面量（`8px`/`1`）会被拒，只能用 `var(--…)` 形式引用既有变量。

## 4. 值语法（仅四种）

1. `#rgb` / `#rrggbb`（大小写不限）；
2. `rgb(r,g,b)`：三参，每参 0–255 十进制整数（可带 `%`，0–100）；
3. `rgba(r,g,b,a)`：前三参同上，`a` 为 0–1 小数或 0–255 整数；
4. `var(--token)`：引用既有自定义属性（`--` + `[a-z0-9-]{2,40}`）。
其他一切（`red`、`hsl()`、`url(...)`、`javascript:`、`expression(`、多值、`!important`）→ 拒绝。

## 5. 安装落位与产物

- 目录：`<dataDir>/themes/<id>/`，内含 `theme.json`（原始字节，校验通过后才落盘）+ `assets/` + 生成的 `override.css` + `installed.json`。
- `installed.json`：`{"id","version","minAppVersion","schemaVersion","appVersion","installedAt"}`（`installedAt` = RFC3339 UTC）。
- `override.css` 由 tokens 生成，三套选择器与 `app.css` 结构对齐：`:root, :root[data-theme=light]`、`:root[data-theme=dark]`、`@media (prefers-color-scheme: dark){ :root[data-theme=follow-system] }`；经既有 `/ui/theme.css` 注入通道生效（RPC 协议不变）。
- 流程：解包到 `<dataDir>/.xtheme-tmp-*` → 全量校验 → 原子 `rename` 到 `themes/<id>`（已存在则拒绝，`force=true` 时旧目录先挪走、失败回滚）。临时目录失败一律清理，不留半成品。
- `assets` 约束：仅 `png/jpg/webp`，单文件 ≤2MB，总数 ≤20，解包总量 ≤32MB；`assets/` 下有未声明文件、或声明了却缺失 → 拒绝。
- 卸载：`Remove` 前校验 id 正则 + 目标必须是含 `theme.json` 的直属子目录（防目录穿越与误删）；`themes/active.txt` 指向被删包时一并清除激活标记。

## 6. 版本门槛

`minAppVersion > 当前 app 版本` → 拒绝安装，返回可读原因（例：`皮肤包 "aurora" 要求 app 版本 ≥ 9.9.9，当前 1.4.19`）。app 版本比较前三段数字，容忍 `v` 前缀与 `-beta`/`+build` 后缀。
