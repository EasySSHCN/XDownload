# XDownload 官网版本号与更新记录自动回写工具
#
# 规范（必读）：凡官网 html / api / 资产变更，发布前必须运行本脚本，
# 更新官网更新记录（site-updates.json）与全站版本号（SITE_VERSION），并
# 在 docs/官网更新历史记录.md 追加小节。漏跑会导致前台版本徽章与更新记录过期。
#
# 用法：
#   python tools/bump-site-version.py \
#     --ver 1.2.0 \
#     --date 2026-11-28 \
#     --summary "官网整体改版：结构对齐 EasyRDP + 全站完整分页 + 下载 Token 化 + API 目录整合" \
#     --item "官网推倒重构|页面结构/布局/脚本对齐 EasyRDP 官网…" \
#     --item "全站完整分页统一|六要素统一…" \
#     --item "…|…"
#
#   --item 格式为 "title|detail"，可重复多次（>=1 条）。
#   脚本定位仓库根（tools/ 的上级目录 website/，再按仓库布局定位 docs/ 与
#   XDownload 仓库），自动完成：
#     1) assets/data/site-updates.json：current 置为 --ver、versions 头部插入新条目、total 自增
#     2) assets/js/main.js：SITE_VERSION 置为 "v<--ver>"
#     3) XDownload/docs/官网更新历史记录.md：追加「## <date> 官网 v<ver>」小节
#
# 附带基本自检：JSON 可解析、SITE_VERSION 行存在、md 小节写入。

import argparse
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
SITE_DIR = os.path.dirname(HERE)  # website/
JSON_PATH = os.path.join(SITE_DIR, "assets", "data", "site-updates.json")
MAIN_JS = os.path.join(SITE_DIR, "assets", "js", "main.js")
# docs/ 在仓库根（website/ 的上级）；兼容 docs 直接位于 website/ 的情况
REPO_ROOT = os.path.dirname(SITE_DIR)
DOCS_MD_CANDIDATES = [
    os.path.join(REPO_ROOT, "docs", "官网更新历史记录.md"),
    os.path.join(SITE_DIR, "docs", "官网更新历史记录.md"),
]


def update_json(ver, date, summary, items):
    with open(JSON_PATH, "r", encoding="utf-8") as f:
        data = json.load(f)
    data["current"] = ver
    data["updatedAt"] = date
    data["total"] = len(data.get("versions", [])) + 1
    data.setdefault("versions", []).insert(0, {
        "ver": ver,
        "date": date,
        "summary": summary,
        "items": [{"title": t, "detail": d} for t, d in items],
    })
    with open(JSON_PATH, "w", encoding="utf-8", newline="\n") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
        f.write("\n")
    # 自检：重新解析
    with open(JSON_PATH, "r", encoding="utf-8") as f:
        json.load(f)


def update_main_js(ver):
    with open(MAIN_JS, "r", encoding="utf-8") as f:
        src = f.read()
    new_src, n = re.subn(r'(var SITE_VERSION = ")v[^"]*(";)', r"\g<1>v" + ver + r"\g<2>", src, count=1)
    if n != 1:
        raise RuntimeError("未能在 main.js 中定位 SITE_VERSION 行")
    with open(MAIN_JS, "w", encoding="utf-8", newline="\n") as f:
        f.write(new_src)


def append_docs_md(ver, date, summary, items):
    path = next((p for p in DOCS_MD_CANDIDATES if os.path.isfile(p)), DOCS_MD_CANDIDATES[0])
    os.makedirs(os.path.dirname(path), exist_ok=True)
    lines = []
    if os.path.isfile(path):
        with open(path, "r", encoding="utf-8") as f:
            lines = f.read().rstrip("\n").split("\n")
    lines += ["", "## %s 官网 v%s" % (date, ver), "", "摘要：" + summary]
    for t, d in items:
        lines += ["", "- **%s**：%s" % (t, d)]
    lines += [""]
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(lines))


def main():
    ap = argparse.ArgumentParser(description="XDownload 官网版本号与更新记录回写（凡官网 html/api/资产变更必须运行）")
    ap.add_argument("--ver", required=True, help="新官网版本号，如 1.2.0（不带 v 前缀）")
    ap.add_argument("--date", required=True, help="发布日期，如 2026-11-28")
    ap.add_argument("--summary", required=True, help="版本摘要一句话")
    ap.add_argument("--force", action="store_true", help="跳过语义化递增校验（应急用，留痕）")
    ap.add_argument("--item", action="append", required=True, metavar="TITLE|DETAIL",
                    help="变更条目，格式 title|detail，可重复")
    args = ap.parse_args()

    # SITE-SEMVER-20261202：官网版本按语义化规则递增（v.X.Y.Z：X=全站架构/改版；Y=新功能模块；
    # Z=缺陷修复与样式文案微调）。禁止直接抄 app 版本号——官网版本与产品版本是两条线。
    data0 = json.load(open(os.path.join("assets", "data", "site-updates.json"), encoding="utf-8"))
    cur = str(data0.get("current", "1.2.0"))
    def _sem(v):
        ps = str(v).lstrip("v").split(".")
        return [int(x) for x in (ps + [0, 0, 0])[:3]]
    a, b = _sem(cur), _sem(args.ver)
    diff = [(i, x, y) for i, (x, y) in enumerate(zip(a, b)) if x != y]
    if not args.force:
        if b < a:
            raise SystemExit("校验失败: 官网版本 %s 不得低于当前 %s（如确需回退请 --force）" % (args.ver, cur))
        if len(diff) != 1:
            raise SystemExit("校验失败: %s -> %s 不满足语义化单档递增（X/Y/Z 只允许一位变化；跨档请 --force 并在发布说明中说明）" % (cur, args.ver))
        i = diff[0][0]
        if abs(diff[0][2] - diff[0][1]) != 1:
            raise SystemExit("校验失败: %s -> %s 在 %s 位跳变 %d（每次官网更新该位 +1；多次积压内容合并发布时请 --force 并在发布说明中说明）"
                             % (cur, args.ver, ["X", "Y", "Z"][i], abs(diff[0][2] - diff[0][1])))
        kind = ["全站架构/改版(X)", "新功能模块上线(Y)", "缺陷修复与样式文案微调(Z)"][i]
        print("官网版本递增口径: %s -> %s（%s）" % (cur, args.ver, kind))
    else:
        print("⚠ 语义化校验已跳过（--force）")
    items = []
    for raw in args.item:
        if "|" not in raw:
            sys.exit("--item 格式必须为 title|detail：%r" % raw)
        t, d = raw.split("|", 1)
        items.append((t.strip(), d.strip()))

    update_json(args.ver, args.date, args.summary, items)
    update_main_js(args.ver)
    append_docs_md(args.ver, args.date, args.summary, items)
    print("OK: 官网版本回写至 %s（site-updates.json / main.js / docs md）" % args.ver)


if __name__ == "__main__":
    main()
