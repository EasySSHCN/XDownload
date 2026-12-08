# -*- coding: utf-8 -*-
import pathlib
root = pathlib.Path(r"B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\website")
routes = {
    "index.html": "index.html",
    "changelog.html": "changelog.html",
    "download.html": "download.html",
    "docs.html": "docs.html",
    "themes.html": "features.html",
}
tpl = (
    '<!doctype html><html lang="{lang}"><meta charset="utf-8">\n'
    "<title>{old} moved - XDownload</title>\n"
    '<meta http-equiv="refresh" content="0; url=/{new}">\n'
    '<link rel="canonical" href="https://xdownload.cn/{new}">\n'
    "<body><p>Redirecting to <a href=\"/{new}\">/{new}</a>\n"
    '<script>location.replace("/{new}");</script></p></body></html>'
)
count = 0
for lang in ("zh", "tw", "ko"):
    d = root / lang
    d.mkdir(exist_ok=True)
    for old, new in routes.items():
        (d / old).write_text(tpl.format(lang=lang, old=old, new=new), encoding="utf-8")
        count += 1
d = root / "en"
d.mkdir(exist_ok=True)
(d / "themes.html").write_text(tpl.format(lang="en", old="themes.html", new="features.html"), encoding="utf-8")
count += 1
print("stubs written:", count)
