# -*- coding: utf-8 -*-
"""Fix x-default links misplaced in <body> (inserted after nav/footer lang-switch <a hreflang>)."""
import io, os, re
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
def read(p): return io.open(p, encoding="utf-8").read()
def write(p, s): io.open(p, "w", encoding="utf-8", newline="\n").write(s)

fixed = []
for dirpath, _, files in os.walk(ROOT):
    for fn in files:
        if not fn.endswith(".html"):
            continue
        fp = os.path.join(dirpath, fn)
        h = read(fp)
        orig = h
        head, sep, rest = h.partition("</head>")
        if not sep:
            continue
        # remove any x-default link found in body
        rest2 = re.sub(r'\s*<link rel="alternate" hreflang="x-default"[^>]*/>\n?', "\n", rest)
        # ensure x-default in head: after canonical if not present in head
        m = re.search(r'<link\s+rel="canonical"\s+href="([^"]*)"', head)
        if m and 'hreflang="x-default"' not in head:
            canon = m.group(1)
            tag = f'  <link rel="alternate" hreflang="x-default" href="{canon}" />\n'
            head = head.replace(m.group(0) + "\n", m.group(0) + "\n" + tag, 1) \
                if (m.group(0) + "\n") in head else head.replace(m.group(0), m.group(0) + "\n" + tag.rstrip("\n"), 1)
        h = head + sep + rest2
        if h != orig:
            write(fp, h)
            fixed.append(os.path.relpath(fp, ROOT))
print(len(fixed), "files fixed:")
print("\n".join(fixed))
