# -*- coding: utf-8 -*-
"""R-20261129-007: 全站 HTML 注入主题守卫脚本 + 主题切换按钮 + 缓存版本号 bump。"""
import io, re, sys, os

ROOT = os.path.dirname(os.path.abspath(__file__))

GUARD = ('<script>(function(){try{var t=localStorage.getItem("xd.site-theme");'
         'if(t!=="light"&&t!=="dark"){t=(window.matchMedia&&window.matchMedia'
         '("(prefers-color-scheme: light)").matches)?"light":"dark";}'
         'document.documentElement.setAttribute("data-theme",t);}'
         'catch(e){document.documentElement.setAttribute("data-theme","dark");}})();</script>')

BTN = ('<button class="theme-toggle" type="button" aria-label="切换到亮色主题" title="切换亮 / 暗 主题">\n'
       '        <svg class="icon-sun" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/></svg>\n'
       '        <svg class="icon-moon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/></svg>\n'
       '      </button>')

RE_NAVTOGGLE = re.compile(r'(<button class="nav-toggle"[^>]*>\s*<span></span><span></span><span></span>\s*</button>)')
RE_CSS_LINK = re.compile(r'(\s*)(<link rel="stylesheet" href=")')
RE_V = re.compile(r'(assets/css/style\.css\?v=)\d+')
RE_JV = re.compile(r'(assets/js/main\.js\?v=)\d+')
RE_HERO_X = re.compile(r'<span style="color:#fff;">X</span>')

targets = []
for dirpath, dirnames, filenames in os.walk(ROOT):
    dirnames[:] = [d for d in dirnames if d not in ('.git',)]
    for fn in filenames:
        if not fn.endswith('.html'):
            continue
        if fn in ('admin.html', 'gw-admin.html'):
            continue
        rel = os.path.relpath(os.path.join(dirpath, fn), ROOT).replace('\\', '/')
        if rel.startswith(('zh/', 'tw/', 'ko/')):
            continue  # 纯跳转页，无 UI
        targets.append(rel)

changed, skipped = [], []
for rel in sorted(targets):
    p = os.path.join(ROOT, rel)
    with io.open(p, 'r', encoding='utf-8') as f:
        html = f.read()
    orig = html
    notes = []

    if 'xd.site-theme' not in html:
        m = RE_CSS_LINK.search(html)
        if not m:
            skipped.append((rel, 'no stylesheet link'))
            continue
        html = html[:m.start()] + m.group(1) + GUARD + '\n  ' + m.group(2) + html[m.end():]
        notes.append('guard')

    if 'theme-toggle' not in html:
        m = RE_NAVTOGGLE.search(html)
        if not m:
            skipped.append((rel, 'no nav-toggle button'))
            continue
        html = html[:m.end()] + '\n      ' + BTN + html[m.end():]
        notes.append('toggle-btn')

    html = RE_V.sub(r'\g<1>40', html)
    html = RE_JV.sub(r'\g<1>35', html)
    html = RE_HERO_X.sub('<span style="color:var(--text);">X</span>', html)

    if html != orig:
        with io.open(p, 'w', encoding='utf-8', newline='') as f:
            f.write(html)
        changed.append((rel, '+'.join(notes)))

print('changed %d pages:' % len(changed))
for rel, n in changed:
    print('  %-28s %s' % (rel, n))
if skipped:
    print('skipped:')
    for rel, why in skipped:
        print('  %-28s %s' % (rel, why))
