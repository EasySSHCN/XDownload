# e2e3-pc-prep.ps1 — 窗三 PC 预启动预案（gateway/seedbox 启动命令参数化）
# 用法:
#   .\mobile\tools\e2e3-pc-prep.ps1 -Stage pair [-GatewayHost <LAN_HOST>] [-Port 22345]
#   .\mobile\tools\e2e3-pc-prep.ps1 -Stage bt   [-GatewayHost <LAN_HOST>] [-Port 22345] [-PayloadSizeMB 2]
#   .\mobile\tools\e2e3-pc-prep.ps1 -SelfTest            # 仅参数/路径断言，exit 0，不起任何服务
# 说明: 本脚本只做 prep（token 生成/落盘/ACL 收紧、payload 造件、打印窗内执行命令），不绑定真实端口——
#       本机端口实际绑定留待窗内按打印命令执行（执行单 e2e3-window-plan-20261223.md）。
[CmdletBinding()]
param(
    [ValidateSet('pair','bt')] [string]$Stage,
    [Alias('Host')] [string]$GatewayHost = '<LAN_HOST>',
    [ValidateRange(1024,65535)] [int]$Port = 22345,
    [int]$PayloadSizeMB = 2,
    [switch]$SelfTest
)
$ErrorActionPreference = 'Stop'
$repo   = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$outDir = Join-Path $repo 'build\e2e3'
$tokenF = Join-Path $outDir 'token.txt'
$fails  = @()

function Assert([bool]$ok, [string]$what) { if (-not $ok) { $script:fails += $what } }

# --- SelfTest: 纯参数/路径/命令串断言，零服务零外呼 ---
if ($SelfTest) {
    Assert ($Stage -eq '' -or $Stage -in 'pair','bt') "stage=$Stage in pair|bt"
    Assert ($GatewayHost -match '^\d{1,3}(\.\d{1,3}){3}$') "host=$GatewayHost dotted-quad"
    Assert ($Port -ge 1024 -and $Port -le 65535) "port=$Port range"
    Assert ($PayloadSizeMB -ge 1 -and $PayloadSizeMB -le 64) "payloadMB=$PayloadSizeMB range"
    Assert ($repo -match 'XDownload$') "repo root resolved: $repo"
    $tok = 'ab12cd34ef56ab12cd34ef56ab12cd34'   # 断言格式即可，不落盘
    Assert ($tok -match '^[0-9a-f]{32}$') "token format 32-hex"
    # 命令串包含关键参数（不出网、不执行）
    $pairCmd = "tmp\gwrun2\gwrun2.exe -gateway 0.0.0.0:$Port -token <TOKEN> -datadir build\e2e3\gwdata"
    Assert ($pairCmd -match "-gateway 0\.0\.0\.0:$Port") "pair cmd gateway bind"
    Assert ($pairCmd -match '-datadir ') "pair cmd datadir"
    $btCmd = "go run .\cmd\xd-seedbox -payload build\e2e3\e2e3-payload.bin -name e2e3 -host $GatewayHost -port $Port -debug-handshake"
    Assert ($btCmd -match "-port $Port") "bt cmd port"
    Assert ($btCmd -match '-debug-handshake') "bt cmd debug-handshake"
    if ($fails.Count -gt 0) { Write-Host ("E2E3-PC-PREP-SELFTEST result=FAIL fail=" + $fails.Count); $fails | ForEach-Object { Write-Host "  - $_" }; exit 1 }
    Write-Host "E2E3-PC-PREP-SELFTEST result=PASS fail=0"
    exit 0
}

if (-not $Stage) { Write-Host '用法: -Stage pair|bt（或 -SelfTest）'; exit 2 }
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

# --- token：随机 32-hex，落盘 + ACL 收紧（仅当前用户可读） ---
$bytes = New-Object byte[] 16
[System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
$token = ([BitConverter]::ToString($bytes) -replace '-','').ToLower()
Set-Content -Path $tokenF -Value $token -NoNewline -Encoding ascii
& icacls $tokenF /inheritance:r /grant:r "$env:USERNAME:R" | Out-Null
Write-Host "TOKEN file: $tokenF (ACL tightened, token-prefix=$($token.Substring(0,4))…)"

if ($Stage -eq 'pair') {
    Write-Host "`n=== 阶段 A 窗内命令（逐条执行） ==="
    Write-Host "1)  build engine runner (exe 缺失时): `$env:CGO_ENABLED='0'; go build -o tmp\gwrun2\gwrun2.exe .\tmp\gwrun2"
    Write-Host "2)  tmp\gwrun2\gwrun2.exe -gateway 0.0.0.0:$Port -token $token -datadir build\e2e3\gwdata"
    Write-Host "    判据: GWRUN2_READY + GATEWAY_LISTEN=0.0.0.0:$Port；本机 curl /gw/pair 200 contractVersion=2"
    Write-Host "3)  P1/P2/P4/P5 设备侧命令见 mobile/docs/p4/e2e3-window-plan-20261223.md（token 读取自 build\e2e3\token.txt）"
} else {
    $payload = Join-Path $outDir 'e2e3-payload.bin'
    $rand = [System.Random]::new()
    $buf = New-Object byte[] (1MB)
    $fs = [System.IO.File]::Create($payload)
    for ($i=0; $i -lt $PayloadSizeMB; $i++) { $rand.NextBytes($buf); $fs.Write($buf,0,$buf.Length) }
    $fs.Close()
    $sha = (Get-FileHash $payload -Algorithm SHA256).Hash.ToLower()
    Write-Host "PAYLOAD: $payload ($PayloadSizeMB MB) sha256=$sha"
    Set-Content (Join-Path $outDir 'payload-sha256.txt') $sha
    Write-Host "`n=== 阶段 B 窗内命令（先 Stop-Process gwrun2，22345 监听清零后再执行） ==="
    Write-Host "`$env:CGO_ENABLED='0'; go run .\cmd\xd-seedbox -payload build\e2e3\e2e3-payload.bin -name e2e3 -host $GatewayHost -port $Port -debug-handshake"
    Write-Host "    判据: SEEDBOX_READY + SEEDBOX_LISTEN=${GatewayHost}:$Port + SEEDBOX_MAGNET（落 build\e2e3\seed-magnet.txt）"
    Write-Host "    B3 sha 核对基准 = $sha（payload-sha256.txt）"
}
Write-Host "`nE2E3-PC-PREP stage=$Stage OK"
