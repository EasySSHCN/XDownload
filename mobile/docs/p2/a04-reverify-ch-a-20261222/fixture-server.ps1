# A-04 复验 fixture v3：TcpListener 手写 HTTP Range 服务器（回环 18082）
param([int]$Port = 18082)
$ErrorActionPreference = 'Stop'
$log = "$PSScriptRoot\fixture.log"
$cache = @{}
function Get-Body([long]$size, [int]$seed) {
    $key = "$size-$seed"
    if (-not $cache.ContainsKey($key)) {
        $b = New-Object byte[] $size
        $r = New-Object System.Random $seed
        $r.NextBytes($b)
        $cache[$key] = $b
    }
    return $cache[$key]
}
$listener = New-Object System.Net.Sockets.TcpListener ([System.Net.IPAddress]::Loopback), $Port
$listener.Start()
Add-Content -Path $log -Value "$(Get-Date -Format o) LISTEN tcp://127.0.0.1:$Port"
while ($true) {
    $client = $listener.AcceptTcpClient()
    try {
        $client.ReceiveTimeout = 15000; $client.SendTimeout = 60000
        $stream = $client.GetStream()
        $reader = New-Object System.IO.StreamReader $stream
        $requestLine = $reader.ReadLine()
        $hdrs = @{}
        while (($h = $reader.ReadLine()) -and $h -ne '') { $p = $h.IndexOf(':'); if ($p -gt 0) { $hdrs[$h.Substring(0,$p).Trim().ToLower()] = $h.Substring($p+1).Trim() } }
        $parts = $requestLine -split ' '
        $path = $parts[1]
        $rangeHdr = $hdrs['range']
        $status = 404; $extra = ''; $body = $null
        if ($path -match '^/a04-([\w.-]+)\.bin') {
            $qsRaw = ($path -split '\?')[1]; $qs = @{}
            if ($qsRaw) { foreach ($kv in ($qsRaw -split '&')) { $p2 = $kv.IndexOf('='); if ($p2 -gt 0) { $qs[$kv.Substring(0,$p2)] = $kv.Substring($p2+1) } } }
            $size = [long]$qs['size']; if (-not $size) { $size = 20971520L }
            $seed = 7; if ($qs['seed']) { $seed = [int]$qs['seed'] }
            $start = 0L; $partial = $false
            if ($rangeHdr -match 'bytes=(\d+)-') { $start = [long]$Matches[1]; $partial = $true }
            $full = Get-Body $size $seed
            $len = $size - $start
            $body = New-Object byte[] $len
            [Array]::Copy($full, $start, $body, 0, $len)
            if ($partial) { $status = 206; $extra = "Content-Range: bytes $start-$($size-1)/$size`r`n" } else { $status = 200 }
        }
        $respHdr = "HTTP/1.1 $status X`r`nContent-Type: application/octet-stream`r`n"
        if ($body -ne $null) { $respHdr += "Content-Length: $($body.Length)`r`n" } else { $respHdr += "Content-Length: 0`r`n" }
        $respHdr += $extra + "Connection: close`r`n`r`n"
        $hdrBytes = [System.Text.Encoding]::ASCII.GetBytes($respHdr)
        $stream.Write($hdrBytes, 0, $hdrBytes.Length)
        if ($body -ne $null) { $stream.Write($body, 0, $body.Length) }
        $stream.Flush()
        $line = "$(Get-Date -Format o) REQ method=$($parts[0]) path=$path range=$rangeHdr status=$status bytes=$(if ($body) { $body.Length } else { 0 })"
        Add-Content -Path $log -Value $line
        $stream.Close()
    } catch {
        Add-Content -Path $log -Value "$(Get-Date -Format o) ERR $($_.Exception.Message)"
        try { $client.Close() } catch {}
    }
}
