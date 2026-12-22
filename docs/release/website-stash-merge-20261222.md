# 官网 stash rel-1421 评审合并与发布（2026-12-22）

## 评审结论（stash rel-1421：On main "2.0 段与 changelog UX WIP 剥离"）
- 涉及 3 文件 148 行新增：website/download.html、website/en/download.html（2.0 移动端下载段落）、website/changelog.html（分页/折叠/每页条数/toast UX）。
- 与 LEAD 既有裁定一致：2.0 卡片链接指向 `https://xdownload.cn/ota/mobile/files/<platform>/<file>`，未改主机、未扩白名单；Harmony 卡片标注 pending + aria-disabled + rel=nofollow；旧 1.x /downloads 卡片保留未动。
- 敏感词扫描（11 模式 + hex32）零命中；无越界内容，准予合并。

## 合并
- 工作区 website/ 有 1.4.21 官网脏改（版本号升级），`git stash apply` 被拒 → 改走「剥离脏改 → checkout → apply stash → 单独提交 → 回放脏改」路径，两边语义均保留，无冲突覆盖。
- commit：`697a35f` 官网: 2.0 段落+changelog UX 收口（stash rel-1421），仅含 3 个 stash 文件（148+/19-）；stash@{0} 已 drop。

## 本地渲染验证（headless Edge CDP :9333）
- 脚本 `docs/tmp-website-stash-verify-20261222/verify-stash-merge.mjs`，10/10 PASS（exit 0）：
  - download/en：2.0 段存在、android/harmony href 精确匹配 /ota/mobile/files/...、harmony pending+nofollow、旧卡片保留。
  - changelog：首页仅最新版展开、页码高亮、head 点击切换、翻页往返保留折叠记忆（CL-COLLAPSE-KEEP）、每页条数 1–100 生效/非法回退 10+toast、首页/末页按钮禁用态。
- 截图：shot-download-2.0.png、shot-download-2.0-section.png、shot-changelog-page1.png（同目录）。
- 注：首版脚本有一处断言伪影（手动展开卡翻页后误断言全收起），修正断言后全过，产品行为正确。

## 发布（198.2.231.95 /www/wwwroot/xdownload.cn）
- 远端时间戳备份：*.bak-stash-202612220745（changelog.html / download.html / en/download.html）。
- scp 3 文件 → chown www:www + chmod 644。
- 回读：远端 sha256sum 与本地完全一致（changelog a02e3fff…、download 049381d2…、en/download 3908da96…）；HTTP 200 + 关键标记抽验（MOBILE20 / OTA-ANDROID-LINK / COLLAPSE-KEEP / PAGE-SIZE）齐全，字节数 82281/25903/21814 与本地一致。

## 回滚点
- 服务器端：`cp /www/wwwroot/xdownload.cn/<file>.bak-stash-202612220745 /www/wwwroot/xdownload.cn/<file>`（en/ 下同名）。
- git：`git revert 697a35f`。
