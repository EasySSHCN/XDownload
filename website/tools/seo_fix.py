# -*- coding: utf-8 -*-
"""XDownload website SEO batch fixer (non-destructive head-tag patch)."""
import io, json, os, re, sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DOMAIN = "https://xdownload.cn"
ICON = DOMAIN + "/assets/img/icon.png"

def read(p):
    with io.open(p, "r", encoding="utf-8") as f:
        return f.read()

def write(p, s):
    with io.open(p, "w", encoding="utf-8", newline="\n") as f:
        f.write(s)

def tag_title(html):
    m = re.search(r"<title[^>]*>(.*?)</title>", html, re.S)
    return m.group(1).strip() if m else ""

def tag_desc(html):
    m = re.search(r'<meta\s+name="description"\s+content="([^"]*)"', html)
    return m.group(1) if m else ""

def tag_canon(html):
    m = re.search(r'<link\s+rel="canonical"\s+href="([^"]*)"', html)
    return m.group(1) if m else ""

def insert_before(head_close, snippet):
    return snippet + head_close

# ---------- social block builders ----------
def social_block(title, desc, url, locale):
    return f"""  <meta property="og:type" content="website">
  <meta property="og:site_name" content="XDownload">
  <meta property="og:locale" content="{locale}">
  <meta property="og:title" content="{title}">
  <meta property="og:description" content="{desc}">
  <meta property="og:url" content="{url}">
  <meta property="og:image" content="{ICON}">
  <meta property="og:image:alt" content="XDownload">
  <meta name="twitter:card" content="summary_large_image">
  <meta name="twitter:title" content="{title}">
  <meta name="twitter:description" content="{desc}">
  <meta name="twitter:image" content="{ICON}">
"""

def ensure_social(html, title, desc, url, locale):
    if 'property="og:type"' in html:
        # fill partial blocks (compare/migrate) only if missing pieces
        add = ""
        for line in social_block(title, desc, url, locale).splitlines(True):
            key = re.search(r'(?:property|name)="([^"]+)"', line)
            if key and (f'{key.group(1)}" content' not in html):
                if key.group(1).startswith(("og:", "twitter:")):
                    add += line
        if add:
            html = html.replace("</head>", add + "</head>", 1)
        return html
    return html.replace("</head>", social_block(title, desc, url, locale) + "</head>", 1)

def add_xdefault(html, url):
    if 'hreflang="x-default"' in html:
        return html
    tag = f'  <link rel="alternate" hreflang="x-default" href="{url}" />\n'
    # insert after last hreflang link line, or after canonical
    lines = html.splitlines(True)
    idx = None
    for i, l in enumerate(lines):
        if 'hreflang=' in l:
            idx = i
    if idx is None:
        idx = next((i for i, l in enumerate(lines) if 'rel="canonical"' in l), None)
    if idx is None:
        return html
    lines.insert(idx + 1, tag)
    return "".join(lines)

def add_meta_robots(html, val):
    if 'name="robots"' in html:
        return re.sub(r'<meta\s+name="robots"\s+content="[^"]*"\s*/?>',
                      f'<meta name="robots" content="{val}">', html)
    return html.replace("<head>", '<head>\n  <meta name="robots" content="%s">' % val, 1)

def set_lang(html, lang):
    return re.sub(r'<html\s+lang="[^"]*"', f'<html lang="{lang}"', html, count=1)

def inject_jsonld(html, obj):
    if obj["@type"] in re.findall(r'"@type"\s*:\s*"([^"]+)"', html):
        return html
    block = '  <script type="application/ld+json">\n  ' + \
        json.dumps(obj, ensure_ascii=False) + '\n  </script>\n'
    return html.replace("</head>", block + "</head>", 1)

APP_ZH = lambda ver: {
    "@context": "https://schema.org", "@type": "SoftwareApplication",
    "name": "XDownload", "operatingSystem": "Windows 10/11",
    "applicationCategory": "UtilitiesApplication", "softwareVersion": ver,
    "license": "https://opensource.org/licenses/MIT",
    "description": "XDownload 是一款 100% 开源（MIT）的跨平台多线程下载管理器 / 加速下载工具，基于 Go + Tauri 2，当前提供 Windows 版。",
    "offers": {"@type": "Offer", "price": "0", "priceCurrency": "CNY"},
    "url": DOMAIN + "/",
}
APP_EN = lambda ver: {
    "@context": "https://schema.org", "@type": "SoftwareApplication",
    "name": "XDownload", "operatingSystem": "Windows 10/11",
    "applicationCategory": "UtilitiesApplication", "softwareVersion": ver,
    "license": "https://opensource.org/licenses/MIT",
    "description": "XDownload is a 100% open source (MIT) cross-platform multi-threaded download manager built on Go + Tauri 2. Windows build available now.",
    "offers": {"@type": "Offer", "price": "0", "priceCurrency": "USD"},
    "url": DOMAIN + "/en/",
}

changes = []
def note(msg):
    changes.append(msg)

# ============ 1. root zh pages ============
root_pages = ["index.html", "features.html", "download.html", "docs.html",
              "changelog.html", "faq.html", "security.html", "contributing.html",
              "license.html", "migrate.html", "compare.html"]
for f in root_pages:
    p = os.path.join(ROOT, f)
    h = read(p)
    url = DOMAIN + "/" if f == "index.html" else f"{DOMAIN}/{f}"
    if tag_canon(h) != url:
        h = re.sub(r'<link\s+rel="canonical"\s+href="[^"]*"\s*/>',
                   f'<link rel="canonical" href="{url}" />', h, count=1)
        note(f"[zh] {f}: canonical 规范化 -> {url}")
    h = add_xdefault(h, DOMAIN + "/")  # x-default -> zh root version
    note(f"[zh] {f}: 补 hreflang x-default")
    h = ensure_social(h, tag_title(h), tag_desc(h), url, "zh_CN")
    note(f"[zh] {f}: 补全 Open Graph + Twitter Card")
    write(p, h)

# index/features/download JSON-LD additions & version bump
h = read(os.path.join(ROOT, "index.html"))
if '"softwareVersion": "1.1.2"' in h:
    h = h.replace('"softwareVersion": "1.1.2"', '"softwareVersion": "1.1.3"')
    note("[zh] index.html: JSON-LD softwareVersion 1.1.2 -> 1.1.3")
write(os.path.join(ROOT, "index.html"), h)

for f, obj in [("features.html", APP_ZH("1.1.3")), ("download.html", APP_ZH("1.1.3"))]:
    p = os.path.join(ROOT, f)
    h = read(p)
    before = h
    h = inject_jsonld(h, obj)
    if h != before:
        note(f"[zh] {f}: 注入 SoftwareApplication JSON-LD")
    write(p, h)

# ============ 2. en pages ============
en_pages = ["index.html", "features.html", "download.html", "docs.html",
            "changelog.html", "faq.html", "security.html", "contributing.html",
            "license.html", "migrate.html", "compare.html"]
for f in en_pages:
    p = os.path.join(ROOT, "en", f)
    h = read(p)
    url = DOMAIN + "/en/" if f == "index.html" else f"{DOMAIN}/en/{f}"
    if tag_canon(h) != url:
        h = re.sub(r'<link\s+rel="canonical"\s+href="[^"]*"\s*/>',
                   f'<link rel="canonical" href="{url}" />', h, count=1)
        note(f"[en] {f}: canonical -> {url}")
    h = add_xdefault(h, DOMAIN + "/")
    note(f"[en] {f}: 补 hreflang x-default")
    h = ensure_social(h, tag_title(h), tag_desc(h), url, "en_US")
    note(f"[en] {f}: 补全 Open Graph + Twitter Card")
    write(p, h)

h = read(os.path.join(ROOT, "en", "index.html"))
h = h.replace('"softwareVersion": "1.1.2"', '"softwareVersion": "1.1.3"')
write(os.path.join(ROOT, "en", "index.html"), h)

for f, obj in [("features.html", APP_EN("1.1.3")), ("download.html", APP_EN("1.1.3"))]:
    p = os.path.join(ROOT, "en", f)
    h = read(p)
    before = h
    h = inject_jsonld(h, obj)
    if h != before:
        note(f"[en] {f}: 注入 SoftwareApplication JSON-LD")
    write(p, h)

# en/download description version mismatch (v1.1.2 -> v1.1.3)
p = os.path.join(ROOT, "en", "download.html")
h = read(p)
if "Download XDownload v1.1.2:" in h:
    h = h.replace("Download XDownload v1.1.2:", "Download XDownload v1.1.3:")
    note("[en] download.html: meta description 版本号 v1.1.2 -> v1.1.3")
write(p, h)

# ============ 3. manual pages ============
MANUAL_TITLES = {
    "index": "用户操作手册", "quick-start": "快速上手", "add-task": "新建下载任务",
    "multi-thread": "多线程 / 分段加速", "bt-magnet": "BT / 磁力下载",
    "browser-extension": "浏览器接管", "webui-rpc": "WebUI 与 aria2 兼容 RPC",
    "settings": "设置面板", "themes": "主题皮肤", "update-notify": "更新与自动升级",
    "feedback": "使用反馈", "faq": "常见操作问题",
}
for name, cn in MANUAL_TITLES.items():
    f = f"{name}.html"
    p = os.path.join(ROOT, "manual", f)
    h = read(p)
    url = f"{DOMAIN}/manual/{f}"
    if tag_canon(h) != url:
        h = re.sub(r'<link\s+rel="canonical"\s+href="[^"]*"\s*/>',
                   f'<link rel="canonical" href="{url}" />', h, count=1)
    if 'rel="alternate"' not in h:
        hl = (f'  <link rel="alternate" hreflang="zh-CN" href="{url}" />\n'
              f'  <link rel="alternate" hreflang="x-default" href="{url}" />\n')
        h = re.sub(r'(<link\s+rel="canonical"[^\n]*\n)', r"\1" + hl, h, count=1)
        note(f"[manual] {f}: 补 hreflang zh-CN 自指 + x-default")
    h = ensure_social(h, tag_title(h), tag_desc(h), url, "zh_CN")
    note(f"[manual] {f}: 补全 Open Graph + Twitter Card")
    bc = {
        "@context": "https://schema.org", "@type": "BreadcrumbList",
        "itemListElement": [
            {"@type": "ListItem", "position": 1, "name": "首页", "item": DOMAIN + "/"},
            {"@type": "ListItem", "position": 2, "name": "用户操作手册",
             "item": DOMAIN + "/manual/index.html"},
            {"@type": "ListItem", "position": 3, "name": cn, "item": url},
        ],
    }
    before = h
    h = inject_jsonld(h, bc)
    if h != before:
        note(f"[manual] {f}: 注入 BreadcrumbList JSON-LD")
    write(p, h)

# ============ 4. redirect stubs zh/tw/ko + en/themes ============
stub_lang = {"zh": "zh-CN", "tw": "zh-TW", "ko": "ko"}
for d, lang in stub_lang.items():
    for f in os.listdir(os.path.join(ROOT, d)):
        if not f.endswith(".html"):
            continue
        p = os.path.join(ROOT, d, f)
        h = read(p)
        h = set_lang(h, lang)
        if 'name="robots"' not in h:
            h = add_meta_robots(h, "noindex, follow")
            note(f"[stub] {d}/{f}: lang={lang} + noindex（跳转存根，canonical 收敛主版本）")
        write(p, h)

p = os.path.join(ROOT, "en", "themes.html")
h = read(p)
if 'name="robots"' not in h:
    h = add_meta_robots(h, "noindex, follow")
    note("[stub] en/themes.html: noindex（跳转存根）")
write(p, h)

# ko/index canonical /index.html -> /
p = os.path.join(ROOT, "ko", "index.html")
h = read(p)
h = h.replace('href="https://xdownload.cn/index.html"', 'href="https://xdownload.cn/"')
write(p, h)

# ============ 5. 404 pages: noindex + remove canonical/hreflang ============
for f in ["404.html", os.path.join("en", "404.html")]:
    p = os.path.join(ROOT, f)
    h = read(p)
    h = re.sub(r'\s*<link\s+rel="canonical"[^\n]*\n', "\n", h)
    h = re.sub(r'\s*<link\s+rel="alternate"[^\n]*\n', "\n", h)
    if 'name="robots"' not in h:
        h = add_meta_robots(h, "noindex")
    else:
        h = add_meta_robots(h, "noindex")
    note(f"[404] {f}: 移除 canonical/hreflang + 加 noindex")
    write(p, h)

# ============ 6. sitemap.xml regenerate ============
pairs = ["", "features.html", "download.html", "docs.html", "changelog.html",
         "faq.html", "security.html", "contributing.html", "license.html",
         "migrate.html", "compare.html"]
LM = "2026-11-28"
urls = []
def url_entry(loc, alts):
    inner = "".join(
        f'\n    <xhtml:link rel="alternate" hreflang="{al}" href="{href}" />'
        for al, href in alts)
    return f"""  <url>
    <loc>{loc}</loc>
    <lastmod>{LM}</lastmod>{inner}
  </url>"""
for f in pairs:
    zh = DOMAIN + "/" if f == "" else f"{DOMAIN}/{f}"
    en = DOMAIN + "/en/" if f == "" else f"{DOMAIN}/en/{f}"
    alts = [("zh-CN", zh), ("en", en), ("x-default", zh)]
    urls.append(url_entry(zh, alts))
    urls.append(url_entry(en, alts))
for name in MANUAL_TITLES:
    f = f"manual/{name}.html"
    u = f"{DOMAIN}/{f}"
    urls.append(url_entry(u, [("zh-CN", u), ("x-default", u)]))
sitemap = ('<?xml version="1.0" encoding="UTF-8"?>\n'
           '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" '
           'xmlns:xhtml="http://www.w3.org/1999/xhtml">\n'
           + "\n".join(urls) + "\n</urlset>\n")
import xml.dom.minidom as md
md.parseString(sitemap)  # validate
write(os.path.join(ROOT, "sitemap.xml"), sitemap)
note(f"sitemap.xml: 重建，{len(urls)} 个 URL（zh+en 成对含 x-default，manual 12 页），lastmod={LM}，XML 校验通过")

# ============ 7. JSON-LD validity check ============
bad = []
for dirpath, _, files in os.walk(ROOT):
    for fn in files:
        if not fn.endswith(".html"):
            continue
        fp = os.path.join(dirpath, fn)
        for m in re.finditer(r'<script type="application/ld\+json">(.*?)</script>',
                             read(fp), re.S):
            try:
                json.loads(m.group(1))
            except Exception as e:
                bad.append((os.path.relpath(fp, ROOT), str(e)))
if bad:
    print("JSON-LD INVALID:", bad)

print("\n".join(changes))
print(f"\nTOTAL CHANGES NOTED: {len(changes)}")
