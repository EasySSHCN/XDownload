# -*- coding: utf-8 -*-
"""Second-pass cleanup: OG dedup + stub noindex."""
import io, os, re

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
def read(p): return io.open(p, encoding="utf-8").read()
def write(p, s): io.open(p, "w", encoding="utf-8", newline="\n").write(s)

notes = []
# 1) Remove pre-existing partial OG blocks (og:title/og:description/og:url/og:site_name lines)
#    that now duplicate the full injected block. Remove the FIRST contiguous partial block
#    only when a duplicate of the same property appears again later.
for sub in ["", "en\\"]:
    for f in ["compare.html", "migrate.html"]:
        p = os.path.join(ROOT, sub, f)
        h = read(p)
        lines = h.splitlines(True)
        # find indices of partial block lines (the earliest occurrence of og:title etc.)
        og_props = ("og:title", "og:description", "og:url", "og:site_name")
        idxs = [i for i, l in enumerate(lines)
                if re.search(r'property="(?:%s)"' % "|".join(og_props), l)]
        if len(idxs) > 4:
            # count per property; drop earliest duplicates
            seen_first = {}
            drop = set()
            for i in idxs:
                prop = re.search(r'property="([^"]+)"', lines[i]).group(1)
                if prop in seen_first:
                    drop.add(i)
                else:
                    seen_first[prop] = i
            lines = [l for i, l in enumerate(lines) if i not in drop]
            write(p, "".join(lines))
            notes.append(f"OG dedup: {sub}{f} 移除 {len(drop)} 行重复 OG")

# 2) Stubs without <head>: insert noindex after <title>, normalize canonical /index.html -> /
for d in ["zh", "tw", "ko"]:
    for f in os.listdir(os.path.join(ROOT, d)):
        if not f.endswith(".html"):
            continue
        p = os.path.join(ROOT, d, f)
        h = read(p)
        orig = h
        if 'name="robots"' not in h:
            h = h.replace("<title>", '<meta name="robots" content="noindex, follow"><title>', 1) \
              if "<title>" in h else h.replace("<head>", '<head><meta name="robots" content="noindex, follow">', 1)
        h = h.replace('href="https://xdownload.cn/index.html"', 'href="https://xdownload.cn/"')
        if h != orig:
            write(p, h)
            notes.append(f"stub fix: {d}/{f}")

p = os.path.join(ROOT, "en", "themes.html")
h = read(p)
if 'name="robots"' not in h:
    h = h.replace("<title>", '<meta name="robots" content="noindex, follow"><title>', 1)
    write(p, h)
    notes.append("stub fix: en/themes.html noindex")

print("\n".join(notes))
