$ErrorActionPreference = "Stop"
$root = "B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload"
$goDir = "$root\xdownload"
$tauriDir = "$root\desktop\src-tauri"
$destDir = "C:\Users\ZhenAn\Desktop\XDownload"

# Kill all
Get-Process | Where-Object {$_.Name -like "xdownload*"} | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep 2

# Sync UI
Remove-Item "$goDir\internal\webui\dist" -Recurse -Force -ErrorAction SilentlyContinue
Copy-Item -Recurse "$goDir\web\dist" "$goDir\internal\webui\dist"
Copy-Item "$goDir\internal\i18n\locales\*.json" "$goDir\internal\webui\dist\locales\" -Force

# Cache-bust index.html
$idx = "$goDir\internal\webui\dist\index.html"
$html = [System.IO.File]::ReadAllText($idx, [System.Text.Encoding]::UTF8)
$html = $html.Replace('href="app.css"', 'href="app.css?v=v1.0.0-beta"')
$html = $html.Replace('src="app.js"', 'src="app.js?v=v1.0.0-beta"')
[System.IO.File]::WriteAllText($idx, $html, [System.Text.UTF8Encoding]::new($false))

# Build core
$env:Path = "C:\Users\ZhenAn\sdk\go1.25.0\bin;" + $env:Path
$env:GOTOOLCHAIN = "auto"
$env:CGO_ENABLED = "0"
Set-Location $goDir
go build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=v1.0.0-beta -X github.com/xdownload/xdownload/internal/update.PubKeyHex=3b7bc7531c308cd9f1fca7e8ea9f023a278a5343837fca4ea6d43c7c1c22758b" -o "$tauriDir\binaries\xdownload-core.exe" ./cmd/XDownload
if ($LASTEXITCODE -ne 0) { throw "core build failed" }

# Build shell
Set-Location $tauriDir
cargo build --release 2>&1 | Out-Null
if ($LASTEXITCODE -ne 0) { throw "shell build failed" }

# Deploy
Remove-Item $destDir -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $destDir | Out-Null
Copy-Item "$tauriDir\target\release\xdownload-desktop.exe" "$destDir\xdownload.exe" -Force
icacls $destDir /reset /t /c 2>&1 | Out-Null

# Verify embedded content
$bytes = [System.IO.File]::ReadAllBytes("$destDir\xdownload.exe")
$text = [System.Text.Encoding]::ASCII.GetString($bytes)
Write-Host "embedded has brand-ver: $($text.Contains('brand-ver'))"
Write-Host "embedded has settings-view: $($text.Contains('settings-view'))"
Write-Host "embedded has dlg-del: $($text.Contains('dlg-del'))"

# Launch
Start-Process "$destDir\xdownload.exe"
Start-Sleep 14

# Verify served UI
$r = Invoke-WebRequest "http://127.0.0.1:16800/ui/" -UseBasicParsing -TimeoutSec 5
Write-Host "served has settings-view: $($r.Content.Contains('settings-view'))"
Write-Host "served has brand-ver: $($r.Content.Contains('brand-ver'))"
Write-Host "served has dlg-del: $($r.Content.Contains('dlg-del'))"

$h = (Get-FileHash "$destDir\xdownload.exe" -Algorithm SHA256).Hash.ToLower()
Write-Host "SHA-256: $h"
"$h  xdownload.exe" | Set-Content "$destDir\xdownload.exe.sha256" -Encoding Ascii
