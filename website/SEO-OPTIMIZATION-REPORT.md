# XDownload 官网 SEO 优化报告

- 站点：https://xdownload.cn
- 审计/修复日期：2026-11-28
- 范围：站点根目录全部 55 个 HTML（根 15 + en 12 + manual 12 + zh/tw/ko 存根 15 + admin 2）、sitemap.xml、robots.txt
- 方式：批量脚本修复（`tools/seo_fix.py` / `seo_fix2.py` / `seo_fix3.py`），不改动任何正文内容与样式；修复后由 `tools/seo_verify.py` 全量校验，**0 遗留问题**。

---

## 一、问题清单（按严重度）

### 🔴 严重（影响收录/排名）

| # | 问题 | 影响范围 |
|---|------|----------|
| S1 | 全站缺 `hreflang="x-default"` | 根 11 页 + en 11 页 + manual 12 页，共 34 个可索引页 |
| S2 | 全站缺 Open Graph / Twitter Card（仅 compare、migrate 有残缺的 4 条 og 且无 og:type/og:image；en 同） | 34 个可索引页社交分享无摘要/配图 |
| S3 | sitemap.xml 完全缺失 manual/ 12 页，且无 x-default 条目 | 手册页面无法被发现 |
| S4 | zh / tw / ko 共 15 个跳转存根页无 `noindex`，且 `<html lang>` 值非法（`zh`、`tw`） | 重复内容风险、爬虫抓取预算浪费 |
| S5 | 404.html 与 en/404.html 可被索引（无 noindex，还带 canonical/hreflang） | 404 页进入索引 |

### 🟡 中等（结构化数据缺失/错误）

| # | 问题 | 影响范围 |
|---|------|----------|
| M1 | features.html / download.html 缺 SoftwareApplication JSON-LD（zh + en 共 4 页） | 搜索富结果 |
| M2 | manual 12 页全部缺 BreadcrumbList JSON-LD | 面包屑富结果 |
| M3 | index.html / en/index.html JSON-LD `softwareVersion` 为 1.1.2，与 latest 版本 v1.1.3 不一致 | 数据准确性 |
| M4 | en/download.html meta description 写 v1.1.2，标题/正文为 v1.1.3 | 数据一致性 |
| M5 | compare/migrate 页补全 OG 后出现重复 og:title/description/url/site_name（修复脚本一次通过时已检出并去重） | 社交抓取解析 |

### 🟢 轻微

| # | 问题 | 说明 |
|---|------|------|
| L1 | ko/index.html 存根 canonical 指向 `/index.html` 而非 `/`（含 zh/tw 同类） | 已统一规范化为 `/` |
| L2 | en/themes.html 存根无 noindex | 已补 |
| L3 | admin.html / gw-admin.html 页面无 meta description（noindex 页可接受，不处理） | robots.txt 已 Disallow |

### ✅ 审计确认无问题的项

- 所有可索引页 title 唯一且带「— XDownload / XDownload」品牌后缀；meta description 唯一、长度合规（中文 70–160 / 英文 70–160 字符）。
- canonical 全部为绝对 URL、自指、与页面语言一致（en 页均指向自身 en URL）。
- faq.html 已有合法 FAQPage JSON-LD（5 组问答）；index / en-index 已有 SoftwareApplication + WebSite JSON-LD（WebSite 无站内搜索，按规范不加 SearchAction）。
- 每页 h1 唯一；全站无缺失 alt 的 `<img>`（logo 等装饰图为 `alt=""`，可接受）。
- robots.txt 已含 `Sitemap: https://xdownload.cn/sitemap.xml` 与 `Disallow: /admin.html、/gw-admin.html、/api/`。
- 站内链接均为相对路径，无 `//` 开头坏链、无 http:// 混用（正文中 `http://127.0.0.1:16800` 为本机 RPC 示例，非外链）。
- sitemap 与各页 canonical 双向一致（34 URL 全部覆盖，无多余/缺失）。

---

## 二、每页修复明细

### 根目录中文页（11 页：index/features/download/docs/changelog/faq/security/contributing/license/migrate/compare）
1. 补 `hreflang="x-default"`（指向 zh 根版本）。
2. 补全 Open Graph（og:type=website / og:site_name / og:locale=zh_CN / og:title / og:description / og:url / og:image=`https://xdownload.cn/assets/img/icon.png` / og:image:alt）与 Twitter Card（summary_large_image + title/description/image）。
3. compare / migrate：去除重复 OG 行并补 og:type、og:locale、og:image、twitter 全套。
4. index.html：JSON-LD softwareVersion 1.1.2 → 1.1.3。
5. features.html、download.html：注入 SoftwareApplication JSON-LD（operatingSystem=Windows 10/11、applicationCategory=UtilitiesApplication、offers price 0 CNY）。
6. index.html：x-default 指向 `https://xdownload.cn/`（canonical 同）。

### 英文页 en/（11 页，同页面一一对应）
1. 补 x-default（x-default 统一指向 zh 版，符合国际惯例）。
2. 补全 OG（og:locale=en_US）+ Twitter Card 全套。
3. features / download：注入 SoftwareApplication JSON-LD（price 0 USD）。
4. en/download.html：description 版本号 v1.1.2 → v1.1.3；en/index.html softwareVersion → 1.1.3。

### manual/ 中文手册（12 页）
1. 每页补 `hreflang="zh-CN"` 自指 + `x-default`（同 URL）。
2. 补全 OG + Twitter Card。
3. 每页注入 BreadcrumbList JSON-LD（首页 → 用户操作手册 → 当前页）。
4. canonical 已自指，保持不变。

### 语言跳转存根（zh/ tw/ ko/ 各 5 页 + en/themes.html，共 16 页）
1. 全部补 `<meta name="robots" content="noindex, follow">`（纯 meta-refresh + JS 跳转，canonical 收敛主版本）。
2. `lang` 修正：`zh → zh-CN`、`tw → zh-TW`、`ko → ko`。
3. canonical 规范化：`/index.html → /`。

### 404 页（404.html、en/404.html）
- 移除 canonical 与 hreflang，加 `<meta name="robots" content="noindex">`。

### sitemap.xml（重建，34 URL）
- zh + en 成对 22 URL，每条含 `zh-CN` / `en` / `x-default` 三条 xhtml:link。
- manual 12 页，含 `zh-CN` 自指 + `x-default`。
- 全部 `<lastmod>2026-11-28</lastmod>`；已排除 404 / admin / gw-admin / 全部跳转存根；XML 解析校验通过。

### robots.txt
- 已合规（Sitemap + Disallow /admin.html、/gw-admin.html、/api/），无改动。

---

## 三、修复后待办（需服务器 / 外部操作）

1. **服务器 301**：zh / tw / ko 存根目前是 meta refresh + JS 跳转，建议在 Nginx/托管层配置 301（如 `/zh/* → /*`、`/tw/* → /*`、`/ko/* → /*`），服务端 301 信号远强于页面内跳转。
2. **`/index.html → /` 301**：避免两个 URL 形态（canonical 已指向 `/`，301 可彻底收敛）。
3. **HTTP→HTTPS 强制跳转 + HSTS**：站内已统一 https，服务器层建议补 80 端口 301。
4. **提交搜索引擎**：
   - Google Search Console：提交 `https://xdownload.cn/sitemap.xml`，用「网址检查」请求编入索引 index、features、download、docs、manual/ 12 页。
   - Bing Webmaster Tools：同样提交 sitemap（可从 GSC 一键导入）。
5. **og:image 建议升级**：当前用 76×76 icon.png，社交平台最佳为 1200×630 PNG/JPG；建议制作一张 `assets/img/og-cover.png` 并批量替换 og:image / twitter:image。
6. **验证富结果**：上线后用 Google Rich Results Test 抽查 faq（FAQPage）、index（SoftwareApplication）、manual 页（BreadcrumbList）。
7. **版本一致性提醒**：页面内仍有多处 `v1.1.2` 文案（data-version 动态替换的部分会自动更新），下次发版时运行 `tools/bump-site-version.py` 同步静态文案与 JSON-LD。

---

## 四、修复统计

- 发现问题项：**14 类**（S1–S5、M1–M5、L1–L3 + OG 去重检出）
- 修复文件：**52 个 HTML + sitemap.xml**（robots.txt 已合规未改）
- 修复操作记录：**105 + 20 + 22 = 147 条**（三次脚本日志合计）
- 遗留问题：**0**（`tools/seo_verify.py` 全量校验通过：hreflang/canonical/sitemap 一致性、JSON-LD 合法性、noindex 覆盖均正常）
