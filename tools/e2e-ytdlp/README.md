# E2E：yt-dlp 桥接（R-20261205-015）离线验证夹具
# 用法（仓库根）：
#   $env:CGO_ENABLED="0"
#   go build -ldflags "-s -w" -o <dataDir>\config\tools\yt-dlp.exe .\tools\e2e-ytdlp\stub-main.go.txt   # 需先把 .txt 复制成 .go（Go 忽略 .txt）
#   go build -o <tmp>\filesrv.exe .\tools\e2e-ytdlp\filesrv-main.go.txt
#   起 filesrv（参数=静态目录，监听 127.0.0.1:17001）→ 起被测引擎 --headless --portable（config 内 ytdlp.enabled=true）
#   POST xdownload.addUri {"urls":["https://www.youtube.com/watch?v=stub-test"]}       → 1 任务 Stub Video.mp4
#   POST xdownload.addUri {"urls":["https://www.youtube.com/playlist?list=stub-list"]} → 2 任务 Part One/Two.mp4
#   断言 aria2.tellStopped 全 complete 且文件字节=2,097,152；再 saveConfig{ytdlp:{enabled:false}} 复测不接管。
# 说明：桩按 URL 是否含 list= 决定输出列表/单视频，单视频 JSON 内含 webm(900k)+mp4(1200k) 两流以验证选流。
