#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
gen-notices.py — THIRD-PARTY-NOTICES 确定性生成器（R-20261207-011）
=================================================================

用法（可在任意目录执行，仓库根按脚本位置自动推导）:

    python tools/gen-notices.py              # 生成并覆写 THIRD-PARTY-NOTICES
    python tools/gen-notices.py --check      # 幂等自检: 与现行文件比对, 一致退出 0
                                             #   (git autocrlf=true 检出的 CRLF 行尾按 LF 规范化后比对)
    python tools/gen-notices.py --diff       # 打印与现行文件的 unified diff, 不写文件
    python tools/gen-notices.py --stdout     # 只打印生成结果, 不写文件
    python tools/gen-notices.py --audit      # 与现行文件逐模块比对(文本/许可证/版权), 逐条报告差异

口径（确定性、可审计，写入本文件即为规范）:

  1. 输入集合 : `go list -deps ./...` 构建闭包，按 CLOSURE_TARGETS 目标矩阵逐目标收集后
                取并集（排除标准库与主模块自身; 不含测试依赖——测试专用模块不入册;
                不用 `go list -m all` 做输入集合）。包集合与 GOOS/GOARCH 相关
                （如 go-webview2/go-winloader 仅进 windows 闭包），固定矩阵保证
                任意宿主平台运行输出相同、且覆盖全部发行形态。
                子进程强制 CGO_ENABLED=0 与清空 GOFLAGS——闭包按纯 Go 构建口径收集,
                cgo 包及其依赖不入册, 且不受调用方环境漂移影响。
  2. 版本校验 : 每个闭包模块的 (path, version) 必须与 `go list -m all` 零偏差,
                任何偏差立即报错退出（防止生成陈旧/漂移清单）。
  3. 许可文本 : 逐模块从 GOMODCACHE/<转义路径>@<转义版本>/ 精确构造模块目录读取。
                转义规则同 golang.org/x/mod module.EscapePath/EscapeVersion:
                仅 ASCII 大写字母 -> '!' + 小写, 其余字符原样保留。
                精确模块路径匹配——禁止 glob/文件名模糊搜索
                （历史缺陷 R-20261207-008: go-sdk 节曾因宽松匹配误嵌 copyright_test.go）。
                模块根目录内按固定优先级取第一个命中的许可文件（每模块只收录一个文件,
                不递归子目录）:
                LICENSE > LICENSE.md > LICENSE.txt > LICENCE > LICENCE.md > LICENCE.txt
                > COPYING > COPYING.md > COPYING.txt > COPYRIGHT > COPYRIGHT.md
                > COPYRIGHT.txt > UNLICENSE > UNLICENSE.txt > NOTICE > NOTICE.md > NOTICE.txt
  4. 编码     : 严格 UTF-8 读取（仅容忍并剥离 BOM）; 解码失败立即报错退出,
                绝不回退 ANSI/GBK（历史缺陷根因: PS5.1 按 ANSI 解码产生 GBK 乱码）。
                行尾统一规范为 LF。
  5. 许可证名 : 内置模式分类 Apache-2.0 / MPL-2.0 / ISC / MIT / BSD-3-Clause /
                BSD-2-Clause; 无法分类立即报错退出。
  6. 版权行   : 仅从许可文件内提取首个真实版权声明行(Copyright 后必须跟
                (c)/(C)/©/年份, 防止误命中 Apache 条款中的
                "copyright notice that is included..." 等句子);
                行内空白保留原文不折叠; 许可文件内无版权行写 '-'。
                口径说明: 现行手修版(R-20261207-008)对个别模块(go-logr/logr、
                go-logr/stdr)曾人工采信源文件头版权行, 生成器不回溯源文件头
                (保持纯机械、可复现; 差异见 --audit 报告)。
  7. 排序     : 模块路径 casefold 升序（与区域设置无关, 保证确定性）。
  8. 幂等     : 输出不含时间戳; go.mod/go.sum 与模块缓存不变 ⇒ 输出逐字节相同,
                且与执行宿主的 GOOS/GOARCH、现行文件的 CRLF/LF 行尾无关。
  9. golang.org/x/* 模块另附 PATENTS 文件（附加专利许可, 非 BSD 条件）,
                按现行口径不收录。
"""

import argparse
import difflib
import os
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

MAIN_MODULE = "github.com/xdownload/xdownload"
OUTPUT_NAME = "THIRD-PARTY-NOTICES"
RULE = "=" * 100

# 许可文件候选（精确文件名，按优先级；绝不模糊匹配）
LICENSE_CANDIDATES = [
    "LICENSE", "LICENSE.md", "LICENSE.txt",
    "LICENCE", "LICENCE.md", "LICENCE.txt",
    "COPYING", "COPYING.md", "COPYING.txt",
    "COPYRIGHT", "COPYRIGHT.md", "COPYRIGHT.txt",
    "UNLICENSE", "UNLICENSE.txt",
    "NOTICE", "NOTICE.md", "NOTICE.txt",
]

# 闭包收集目标矩阵（口径 1）：`go list -deps ./...` 的包集合随 GOOS/GOARCH 变化
# （实测本仓库：windows 89 个模块；linux/darwin/android 87 个——go-webview2 与
# go-winloader 仅进 windows 闭包）。逐目标收集取并集，使输出与执行宿主无关，
# 且覆盖全部发行形态（Windows 便携版 / 网关 / macOS / Android 壳）。
CLOSURE_TARGETS = (
    ("windows", "amd64"),
    ("windows", "arm64"),
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("darwin", "amd64"),
    ("darwin", "arm64"),
    ("android", "arm64"),
)

COPYRIGHT_RE = re.compile(r"(?im)^\s*copyright\s+(?:\(c\)\s*|\(C\)\s*|©\s*|\d{4}).*$")


class GenError(Exception):
    pass


def die(msg: str) -> "GenError":
    return GenError(msg)


@dataclass
class Module:
    path: str
    version: str
    license: str
    copyright: str
    text: str
    license_file: str


def run_go(repo: Path, args: list, target: tuple = None) -> str:
    exe = os.environ.get("GO", "go")
    env = dict(os.environ)
    env["CGO_ENABLED"] = "0"  # 口径写死: 构建闭包按 CGO_ENABLED=0 收集(cgo 包不入册),
    env.pop("GOFLAGS", None)  # 防调用方 GOFLAGS 漂移影响闭包与模块图。
    # GOOS/GOARCH 仅由 target 显式给定（闭包收集逐目标设置），否则清除调用方残留，
    # 防宿主环境漂移影响 `go list -m all` 等调用。
    env.pop("GOOS", None)
    env.pop("GOARCH", None)
    if target is not None:
        env["GOOS"], env["GOARCH"] = target
    label = " ".join(args)
    if target is not None:
        label += f" (GOOS={target[0]} GOARCH={target[1]})"
    try:
        proc = subprocess.run(
            [exe] + args, cwd=str(repo), capture_output=True,
            text=True, encoding="utf-8", errors="strict", env=env,
        )
    except OSError as e:
        raise die(f"无法运行 go: {e}")
    if proc.returncode != 0:
        raise die(f"go {label} 失败 (exit {proc.returncode}):\n{proc.stderr.strip()}")
    return proc.stdout


def parse_pairs(text: str) -> list:
    pairs = []
    for line in text.splitlines():
        line = line.strip()
        if not line:
            continue
        if "|" not in line:
            raise die(f"go list 输出行缺少 '|' 分隔: {line!r}")
        path, _, version = line.rpartition("|")
        pairs.append((path, version))
    return pairs


def escape_string(s: str) -> str:
    """Go 模块缓存目录名转义规则（golang.org/x/mod module.escapeString，
    EscapePath 与 EscapeVersion 共用同一实现）：仅 ASCII 大写字母 -> '!' + 小写
    （'A'->'!a'），其余字符（'/' '-' '.' '_' '~' '+' 等）一律原样保留。
    与 Go 不一致会把模块目录算错（口径 3）；模块路径与版本号都须经此转义。"""
    return "".join("!" + ch.lower() if "A" <= ch <= "Z" else ch for ch in s)


def classify_license(text: str) -> str:
    """判定主许可证: 取各许可特征在文本中最早命中位置最小的那一个
    (混合许可文件按首个许可为准, 与 go-licenses 口径一致);
    BSD 命中后按是否含第三条款细分 3/2 条款。无法识别报错退出。"""
    tl = text.lower()
    hits = []
    m = re.search(r"apache license.*?version 2", tl, re.DOTALL)
    if m:
        hits.append((m.start(), "Apache-2.0"))
    m = re.search(r"mozilla public license", tl)
    if m:
        hits.append((m.start(), "MPL-2.0"))
    m = re.search(
        r"permission to use, copy, modify, and(?: ?/or | )distribute this software", tl
    )
    if m:
        hits.append((m.start(), "ISC"))
    m = re.search(r"permission is hereby granted, free of charge", tl)
    if m:
        hits.append((m.start(), "MIT"))
    m = re.search(r"redistribution and use in source and binary forms", tl)
    if m:
        third = re.search(r"neither the name|nor the names of its", tl)
        hits.append((m.start(), "BSD-3-Clause" if third else "BSD-2-Clause"))
    if not hits:
        raise die("许可证类型无法识别（需人工确认后再扩充分类器）")
    hits.sort()
    return hits[0][1]


def extract_copyright(text: str) -> str:
    m = COPYRIGHT_RE.search(text)
    if m:
        return m.group(0).strip()  # 保留原文行内空白, 不折叠
    return "-"


def read_license_strict(path: Path) -> str:
    data = path.read_bytes()
    try:
        text = data.decode("utf-8-sig")  # 严格 UTF-8, 仅容忍并剥离 BOM
    except UnicodeDecodeError as e:
        raise die(f"非严格 UTF-8 文件（拒绝回退 ANSI/GBK）: {path}\n  {e}")
    return text.replace("\r\n", "\n").replace("\r", "\n")


def collect_modules(repo: Path, modcache: Path) -> list:
    closure_tpl = (
        "{{if and (not .Standard) .Module}}{{.Module.Path}}|{{.Module.Version}}{{end}}"
    )
    # 口径 1：逐目标收集闭包后取并集（与执行宿主的 GOOS/GOARCH 无关）。
    pairs = []
    for target in CLOSURE_TARGETS:
        pairs += parse_pairs(
            run_go(repo, ["list", "-deps", "-f", closure_tpl, "./..."], target)
        )
    modall = dict(parse_pairs(run_go(repo, ["list", "-m", "-f", "{{.Path}}|{{.Version}}", "all"])))

    # 零偏差校验（go list -deps -f 对每个包各输出一行, 同模块多包需按 (path,version) 去重）
    uniq = sorted(set(pairs))
    mods = []
    for path, version in uniq:
        if path == MAIN_MODULE:
            continue  # 主模块自身不入册
        if not version:
            raise die(f"闭包模块缺版本号: {path}")
        if path not in modall:
            raise die(f"零偏差校验失败: 闭包模块 {path} 不在 go list -m all 中")
        if modall[path] != version:
            raise die(
                f"零偏差校验失败: {path} 闭包版本={version} 模块图版本={modall[path]}"
            )
        mods.append((path, version))

    result = []
    for path, version in sorted(mods, key=lambda m: (m[0].casefold(), m[0])):
        moddir = modcache / (escape_string(path) + "@" + escape_string(version))
        if not moddir.is_dir():
            raise die(f"模块缓存目录不存在: {moddir}")
        present = {p.name for p in moddir.iterdir() if p.is_file()}
        chosen = next((c for c in LICENSE_CANDIDATES if c in present), None)
        if chosen is None:
            raise die(f"模块无 LICENSE/COPYING/COPYRIGHT/UNLICENSE/NOTICE 文件: {moddir}")
        text = read_license_strict(moddir / chosen)
        lic = classify_license(text)
        cr = extract_copyright(text)
        result.append(Module(path, version, lic, cr, text.rstrip("\n"), chosen))
    return result


def render_header(mods: list) -> str:
    counts = {}
    for m in mods:
        counts[m.license] = counts.get(m.license, 0) + 1
    stat = ", ".join(
        f"{name} x{counts[name]}"
        for name in sorted(counts, key=lambda n: (-counts[n], n.casefold(), n))
    )
    hdr = f"""THIRD-PARTY-NOTICES
===================

This file aggregates the license notices of the third-party Go modules in
the build closure of `go list -deps ./...` for XDownload (internal
third-party dependencies only; the XDownload project itself and test-only
modules are excluded).

Deterministically generated by tools/gen-notices.py (no timestamps; rerunning
with an unchanged go.mod/go.sum and module cache reproduces this file
byte-for-byte — verify with: python tools/gen-notices.py --check):
  - module set: union of the `go list -deps ./...` closures across release
    targets (windows/linux/darwin/android; amd64 and arm64), cross-checked
    against `go list -m all` with zero version deviation (enforced, errors
    out otherwise);
  - license texts: read verbatim from GOMODCACHE/<module>@<version>/ via exact
    module path matching (no fuzzy file lookup), strict UTF-8 decoding only;
  - license classification: Apache-2.0 / MPL-2.0 / ISC / MIT / BSD-3-Clause /
    BSD-2-Clause pattern match; sections ordered by casefolded module path;
  - golang.org/x/* modules also ship a PATENTS file (an additional patent
    grant, not a condition of the BSD license); it is not reproduced here.

License types across all modules: {stat}.
A '-' copyright entry means the module's license file contains no explicit
copyright line (attribution may live in upstream source-file headers, which
this generator does not read; common for MPL-2.0 modules). The full license
text remains authoritative.

Module inventory
----------------
"""
    inv = "".join(f"{m.path} {m.version}  [{m.license}]\n" for m in mods)
    body = "\nFull license texts\n------------------\n\n"
    entries = "".join(
        f"{RULE}\n== {m.path} {m.version} ==\nLicense: {m.license}\n"
        f"Copyright: {m.copyright}\n\n{m.text}\n\n"
        for m in mods
    )
    return hdr + inv + body + entries + RULE + "\n"


def render(mods: list) -> str:
    # 口径 7 的排序在渲染层收敛：输出与输入顺序无关（collect_modules 已排过序，
    # 此处是确定性的一道保险——render 是纯函数，不应依赖调用方先排序）。
    return render_header(sorted(mods, key=lambda m: (m.path.casefold(), m.path)))


INV_HEADER = "Module inventory"
INV_RULE = "----------------"


def parse_existing(text: str):
    """解析现行 NOTICES 文件。

    返回 (inventory, sections):
      inventory: [(path, version, license)] 按旧文件顺序;
      sections:  {path: (license, copyright, text)}。
    采用逐行状态机（不依赖大正则回溯）; 解析完整性强校验:
    inventory 行数 == 节数 == '=='标题数, 不一致即报错（防错位静默通过）。
    """
    lines = text.split("\n")
    n = len(lines)
    inventory = []
    sections = {}
    i = 0
    # 1) inventory 段
    while i < n and lines[i] != INV_HEADER:
        i += 1
    if i + 1 < n and lines[i + 1] == INV_RULE:
        i += 2
        while i < n and lines[i].strip():
            m = re.match(r"^(\S+) (\S+)  \[(.+)\]$", lines[i])
            if not m:
                raise die(f"现行文件 inventory 行无法解析: {lines[i]!r}")
            inventory.append((m.group(1), m.group(2), m.group(3)))
            i += 1
    # 2) 节段
    while i < n:
        if lines[i] == RULE and i + 1 < n and lines[i + 1].startswith("== ") and lines[i + 1].endswith(" =="):
            m = re.match(r"^== (\S+) (\S+) ==$", lines[i + 1])
            if not m:
                raise die(f"现行文件节标题无法解析: {lines[i + 1]!r}")
            path, version = m.group(1), m.group(2)
            if not lines[i + 2].startswith("License: ") or not lines[i + 3].startswith("Copyright: "):
                raise die(f"现行文件节头字段异常: {path}")
            lic = lines[i + 2][len("License: "):]
            cr = lines[i + 3][len("Copyright: "):]
            if lines[i + 4] != "":
                raise die(f"现行文件节头后应紧跟空行: {path}")
            j = i + 5
            buf = []
            while j < n and lines[j] != RULE:
                buf.append(lines[j])
                j += 1
            if j >= n:
                raise die(f"现行文件节未找到终止分隔线: {path}")
            while buf and buf[-1] == "":
                buf.pop()
            sections[path] = (lic, cr, "\n".join(buf))
            i = j
        else:
            i += 1
    # 3) 完整性强校验
    inv_paths = [p for p, _, _ in inventory]
    if len(inv_paths) != len(set(inv_paths)):
        raise die("现行文件 inventory 存在重复模块")
    if set(inv_paths) != set(sections):
        miss_inv = sorted(set(inv_paths) - set(sections))
        miss_sec = sorted(set(sections) - set(inv_paths))
        raise die(
            f"现行文件解析完整性失败: inventory {len(inv_paths)} 项 vs 节 {len(sections)} 个"
            f"（inventory 独有 {miss_inv[:5]}, 节独有 {miss_sec[:5]}）"
        )
    return inventory, sections


def audit(repo: Path, mods: list, old_text: str) -> int:
    inventory, old = parse_existing(old_text)
    old_ver = {p: v for p, v, _ in inventory}
    new = {m.path: m for m in mods}
    issues = []
    for p in sorted(set(old_ver) - set(new), key=str.casefold):
        issues.append(f"- 仅旧文件存在(应为测试专用或已移出构建闭包): {p} {old_ver[p]}")
    for p in sorted(set(new) - set(old_ver), key=str.casefold):
        issues.append(f"- 仅新文件存在(新进构建闭包): {p} {new[p].version}")
    for p in sorted(set(old_ver) & set(new), key=str.casefold):
        ov, ol, oc, ot = old_ver[p], *old[p]
        nm = new[p]
        if ov != nm.version:
            issues.append(f"- {p}: 版本 {ov} -> {nm.version}")
        if ol != nm.license:
            issues.append(f"- {p}: 许可证标注 {ol} -> {nm.license}")
        if oc != nm.copyright:
            issues.append(f"- {p}: 版权行 {oc!r} -> {nm.copyright!r}")
        if ot.rstrip("\n") != nm.text:
            dl = list(difflib.unified_diff(ot.splitlines(), nm.text.splitlines(), lineterm=""))
            n = max(0, len(dl) - 2)
            issues.append(f"- {p}: 许可文本不同 (diff 行数 {n})")
            issues.extend("    " + l for l in dl[:24])
    if issues:
        print(f"与现行 {OUTPUT_NAME} 的差异（{len(issues)} 条）:")
        print("\n".join(issues))
        return 1
    print(f"与现行 {OUTPUT_NAME} 逐模块等价（{len(mods)} 个模块: 版本/许可证/版权/文本全部一致）。")
    return 0


def read_existing(path: Path):
    """读现行文件用于比对，返回 (按 LF 规范化的文本, 原始字节)。

    本仓库 core.autocrlf=true：git 检出会把 LF 写成 CRLF，逐字节比对会对着
    内容完全一致的文件误报不一致。比对模式（--check/--diff/--audit）一律按
    LF 规范化后比对；仅行尾不同的情形由 --check 单独说明（仍退出 0）。解码
    失败（如历史 GBK 乱码）以 U+FFFD 保留，随后比对必然不等 → 自检失败，
    不掩盖文件损坏。
    """
    raw = path.read_bytes()
    text = raw.decode("utf-8", errors="replace")
    return text.replace("\r\n", "\n"), raw


def main() -> int:
    # Windows 控制台默认 GBK: 生成器一切输出强制 UTF-8(不可编码字符替换, 绝不中断)
    for _s in (sys.stdout, sys.stderr):
        try:
            _s.reconfigure(encoding="utf-8", errors="replace")
        except Exception:
            pass
    ap = argparse.ArgumentParser(description="THIRD-PARTY-NOTICES 确定性生成器")
    ap.add_argument("--check", action="store_true",
                    help="幂等自检: 与现行文件比对(CRLF 检出形态按 LF 规范化), 一致退出 0")
    ap.add_argument("--diff", action="store_true", help="打印与现行文件的 unified diff")
    ap.add_argument("--stdout", action="store_true", help="只打印生成结果")
    ap.add_argument("--audit", action="store_true", help="与现行文件逐模块比对差异")
    ap.add_argument("--output", default=None, help="输出路径（默认仓库根 THIRD-PARTY-NOTICES）")
    args = ap.parse_args()

    repo = Path(__file__).resolve().parent.parent
    out_path = Path(args.output) if args.output else repo / OUTPUT_NAME

    modcache = Path(run_go(repo, ["env", "GOMODCACHE"]).strip())
    mods = collect_modules(repo, modcache)
    content = render(mods)

    old_text = None
    old_raw = None
    if out_path.exists():
        old_text, old_raw = read_existing(out_path)

    if args.audit:
        if old_text is None:
            print(f"现行 {out_path} 不存在", file=sys.stderr)
            return 1
        return audit(repo, mods, old_text)

    if args.stdout:
        sys.stdout.buffer.write(content.encode("utf-8"))
        return 0

    if args.diff:
        if old_text is None:
            print(f"现行 {out_path} 不存在", file=sys.stderr)
            return 1
        dl = list(difflib.unified_diff(
            old_text.splitlines(), content.splitlines(),
            fromfile="THIRD-PARTY-NOTICES(current)", tofile="THIRD-PARTY-NOTICES(generated)",
            lineterm="",
        ))
        sys.stdout.buffer.write(("\n".join(dl) + "\n").encode("utf-8"))
        return 1 if dl else 0

    if args.check:
        if old_text is None:
            print(f"幂等自检失败: {out_path} 不存在", file=sys.stderr)
            return 1
        if old_text == content:
            if old_raw != content.encode("utf-8"):
                print(f"OK: 生成结果与现行 {out_path} 逐字符一致（{len(mods)} 个模块, "
                      f"{len(content)} 字符；现行文件为 CRLF 行尾——git autocrlf=true "
                      f"检出形态，规范写出口径为 LF）。")
                return 0
            print(f"OK: 生成结果与现行 {out_path} 逐字节一致（{len(mods)} 个模块, {len(content)} 字符）。")
            return 0
        print(f"幂等自检失败: 生成结果与现行文件不一致（详见 --diff / --audit）。", file=sys.stderr)
        return 1

    out_path.write_bytes(content.encode("utf-8"))
    print(f"已写入 {out_path}: {len(mods)} 个模块, {len(content)} 字符。")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except GenError as e:
        print(f"错误: {e}", file=sys.stderr)
        sys.exit(1)
