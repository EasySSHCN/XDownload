# XDownload 鸿蒙 · 真机旋转人工验收清单（W-H1）

**日期**：2026-12-03　**bundle**：cn.xdownload.mobile 1.3.0（1030000）
**对应改动**：module.json5 `orientation: auto_rotation`；配置卡片 constraintSize(maxWidth 640) 限宽居中；错误页 constraintSize(maxWidth 480) 限宽居中；Index mediaquery(min-width 600vp) + hilog 断点日志。Web 态 ArkWeb 随窗口伸缩（旋转不重载）。

> ⚠️ 模拟器（x86_64 API 19, hdc 127.0.0.1:5555）无旋转注入 API、uitest 无法 resize 模拟器窗口——断点重算验证方式为 DevEco 浮动模拟器窗口手动拖拽边缘。**真机旋转必须人工验收**，本清单逐项打勾归档。

## 1. 竖屏 ↔ 横屏往返：不闪退 / 不重载 / 不丢状态
- [ ] 配置态：输入网关地址/Token → 旋转 → 输入保留 → 转回竖屏仍在
- [ ] Web 态：ArkWeb 加载网关 WebUI → 旋转 → **页面不重载**、下载任务/进度保持（GatewayWebView 由 @State webUrl 驱动，旋转不触发重载；WebUI 内部响应式承接断点）
- [ ] 连接测试结果文案（可达/失败 + 耗时）旋转后保留
- [ ] 错误页（断网模拟）旋转后仍显示、重试/重新配置按钮可用

## 2. 两断点布局正确渲染，无溢出 / 遮挡
- [ ] 竖屏：配置卡片全宽（<640vp 不受限）
- [ ] 横屏（≥600vp）：配置卡片 ≤640vp 居中，无超宽拉伸；错误页内容 ≤480vp 居中
- [ ] Web 态网关页面横屏无横向溢出（WebUI 自身响应式）

## 3. 软键盘弹出时输入行可见
- [ ] 配置态地址/Token 输入框聚焦 → 键盘弹出 → 输入框与「保存并进入」按钮可见（ArkUI 默认键盘避让 + 外层 Scroll 语义由布局自然承接）

## 4. 安全区四边不遮挡交互元素
- [ ] 竖屏：状态栏不遮挡品牌区
- [ ] 横屏：左右挖孔不遮挡卡片与 Web 内容（默认安全区避让；若遮挡截图后补 expandSafeArea/padding）

## 5. 横竖屏截屏归档
- [ ] 竖屏配置态截图：`docs/harmony-rotate-portrait-config.jpeg`
- [ ] 横屏配置态（卡片居中）截图：`docs/harmony-rotate-landscape-config.jpeg`
- [ ] 横屏错误页（限宽居中）截图：`docs/harmony-rotate-landscape-error.jpeg`

## 模拟器验证记录（自动化部分）
- [x] hilog 断点日志：`xdownload-hap` TAG 输出 `bp[init|change] wide=… display=WxH density=…`
- [x] 构建装机：hvigorw assembleHap SUCCESSFUL + hdc app install + aa start 启动截屏（见会话报告）
- [ ] 真机旋转：人工按上述 5 项验收（无注入 API，如实手工执行）
