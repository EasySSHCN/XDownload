$ErrorActionPreference = "Stop"
$goDir = "B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\xdownload"
$tauriDir = "B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\desktop\src-tauri"
$destDir = "C:\Users\ZhenAn\Desktop\XDownload"

# Kill all
Get-Process | Where-Object {$_.Name -like "xdownload*"} | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep 2

# Clean previous data
Remove-Item $destDir -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $destDir | Out-Null

# Sync UI (UTF-8 byte-exact copy)
Remove-Item "$goDir\internal\webui\dist" -Recurse -Force -ErrorAction SilentlyContinue
Copy-Item -Recurse "$goDir\web\dist" "$goDir\internal\webui\dist"
Copy-Item "$goDir\internal\i18n\locales\*.json" "$goDir\internal\webui\dist\locales\" -Force

# Build Go core (embeds UI via go:embed)
$env:Path = "C:\Users\ZhenAn\sdk\go1.25.0\bin;" + $env:Path
$env:GOTOOLCHAIN = "auto"
$env:CGO_ENABLED = "0"
Set-Location $goDir
go build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=v1.0.0-beta -X github.com/xdownload/xdownload/internal/update.PubKeyHex=3b7bc7531c308cd9f1fca7e8ea9f023a278a5343837fca4ea6d43c7c1c22758b" -o "$tauriDir\binaries\xdownload-core.exe" ./cmd/XDownload
if ($LASTEXITCODE -ne 0) { throw "core build failed" }

# Build Tauri shell (embeds core binary via include_bytes!)
Set-Location $tauriDir
cargo build --release 2>&1 | Out-Null
if ($LASTEXITCODE -ne 0) { throw "shell build failed" }

# Deploy
Copy-Item "$tauriDir\target\release\xdownload-desktop.exe" "$destDir\xdownload.exe" -Force
icacls $destDir /reset /t /c 2>&1 | Out-Null

# Verify
$h = (Get-FileHash "$destDir\xdownload.exe" -Algorithm SHA256).Hash.ToLower()
Write-Host "DEPLOYED: $destDir\xdownload.exe"
Write-Host "SHA-256: $h"
"$h  xdownload.exe" | Set-Content "$destDir\xdownload.exe.sha256" -Encoding Ascii
