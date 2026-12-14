# -*- coding: utf-8 -*-
"""Final verification of SEO fixes."""
import io, json, os, re
import xml.etree.ElementTree as ET

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
problems = []
rows = []
for dirpath, dirs, files in os.walk(ROOT):
    dirs[:] = [d for d in dirs if d not in ("releases", "tools", "assets")]
    for fn in files:
        if not fn.endswith(".html"):
            continue
        fp = os.path.join(dirpath, fn)
        rel = os.path.relpath(fp, ROOT)
        h = io.open(fp, encoding="utf-8").read()
        head = h.split("</head>", 1)[0]
        body = h.split("</head>", 1)[1] if "</head>" in h else ""
        has_head = "<head" in h
        hl = re.findall(r'hreflang="([^"]*)"', head)
        hl_u = sorted(set(hl))
        xd_head = "x-default" in hl_u
        xd_body = "x-default" in body
        ld = sorted(set(re.findall(r'"@type"\s*:\s*"(?:[^"]*?)([A-Za-y]+)"', h)))
        ld = sorted(set(re.findall(r'"@type"\s*:\s*"([^"]+)"', h)))
        noindex = 'content="noindex' in h
        og = 'property="og:type"' in head
        tw = 'twitter:card' in head
        canon = re.search(r'rel="canonical"\s+href="([^"]*)"', head)
        canon = canon.group(1) if canon else None
        # JSON-LD validity
        for m in re.finditer(r'<script type="application/ld\+json">(.*?)</script>', h, re.S):
            try:
                json.loads(m.group(1))
            except Exception as e:
                problems.append(f"{rel}: JSON-LD invalid: {e}")
        rows.append((rel, has_head, xd_head, xd_body, ",".join(hl_u), noindex, og, tw, canon, "/".join(ld)))
        if xd_body:
            problems.append(f"{rel}: x-default still in body")
        if not has_head and not noindex:
            problems.append(f"{rel}: no <head> and no noindex")

for r in rows:
    print("{0:<30} head={1} xd={2}{3} hl=[{4}] noindex={5} og={6} tw={7} canon={8} ld={9}".format(*r))

# sitemap
sm = io.open(os.path.join(ROOT, "sitemap.xml"), encoding="utf-8").read()
try:
    root = ET.fromstring(sm)
    locs = [e.text for e in root.iter("{http://www.sitemaps.org/schemas/sitemap/0.9}loc")]
    print(f"\nsitemap OK: {len(locs)} URLs")
    for l in locs:
        # every sitemap URL should exist as canonical on some page or manual page
        pass
except Exception as e:
    problems.append(f"sitemap invalid: {e}")

# sitemap vs canonical coverage
canons = set()
for dirpath, dirs, files in os.walk(ROOT):
    dirs[:] = [d for d in dirs if d not in ("releases", "tools", "assets")]
    for fn in files:
        if fn.endswith(".html"):
            c = io.open(os.path.join(dirpath, fn), encoding="utf-8").read()
            m = re.search(r'rel="canonical"\s+href="([^"]*)"', c.split("</head>", 1)[0])
            if m:
                canons.add(m.group(1))
missing = [c for c in canons if c not in locs and c != "https://xdownload.cn/404.html" and c != "https://xdownload.cn/en/404.html"]
extra = [l for l in locs if l not in canons]
if missing:
    problems.append(f"canonical URLs not in sitemap: {missing}")
if extra:
    problems.append(f"sitemap URLs with no canonical page: {extra}")

print("\nPROBLEMS:", len(problems))
for p in problems:
    print(" -", p)
