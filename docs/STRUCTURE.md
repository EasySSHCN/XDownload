# XDownload 路径结构（2026-11-28 重组）

统一规范：`项目\端名\版本号\产物`

- 软件端\v<版本>\产物\   ← SHA256SUMS.txt + XDownload-<ver>-portable.exe(.sig) + xdownload-api.exe（原 dist\v<ver>）
- 网关端\current\产物\   ← xdownload-api.exe / xdownload-api-linux / web-deploy.tar.gz（API 服务二进制）
- 网站端\current\产物\   → junction → website\（唯一站点源，含 versions\ 与 releases\）

- 兼容：dist\v1.0.0 ... dist\v1.1.2 已改为 junction 指向 软件端\v<版本>\产物，旧脚本路径继续可用
- website\ 为站点唯一源（此前 website\ 与 website-release\ 已合并）；desktop\ XDownload\ extension\ repo\ 源码不动