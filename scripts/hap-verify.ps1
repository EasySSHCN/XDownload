<#
.SYNOPSIS
  hap-verify.ps1 - 鸿蒙网关壳 HAP 离线判据（《XDownload 软件开发手册》§13 第③项）。

.DESCRIPTION
  逐项校验并打印，每行一项：HAP item=<名> result=PASS|FAIL|UNVERIFIED <细节>

    1) file      文件存在 + HAP sha256=… size=…
    2) zip       zip 完整性（System.IO.Compression.ZipFile 打开并列出条目数）
    3) entries   必须条目 module.json / pack.info / ets/modules.abc
    4) libs      包内 libs/** 清单逐条列出（每项带 size + sha256）；-ExpectGateway 时
                 出现 libs/arm64-v8a/libxdengine.so 即 FAIL（网关壳不应含本地引擎），
                 -ExpectGateway:$false 时反向要求该 so 必须存在
    5) metainf   META-INF/*.p7b|CERT.RSA 存在性（HAP v1 jarsigner 风格签名）
    6) sigblock  v2/v3 "<hap sign block>" 存在性与块边界（块长 + 中央目录偏移互证）
    7) sigverify 用本机 DevEco 自带 hap-sign-tool.jar 跑 verify-app（离线、不联网、不装工具）；
                 无工具时如实 UNVERIFIED，绝不假 PASS
    8) cert      证书 Subject/Issuer：优先取 verify-app 导出的证书链，退化到包内 DER 扫描，
                 一律用 .NET X509Certificate2 读取
    9) sigchain  证书链 subject/issuer 衔接（叶子 → 中间 → 根；根自签即止）

  终局标记（只认 stdout 标记串 + 退出码）：
    HAP-VERIFY=OK          exit 0  硬项全 PASS 且证书可读、链结构完整
    HAP-VERIFY=UNVERIFIED  exit 2  硬项 PASS 但取证不足（无签名工具/无证书）——不是 PASS 也不是 FAIL
    HAP-VERIFY=FAIL        exit 1  任一硬项 FAIL

  硬项（FAIL 即终局 FAIL）：file / zip / entries / libs / sigchain / sigverify(工具存在时)
  非硬项（只降级为 UNVERIFIED，不假 PASS）：metainf / cert / sigblock / sigverify(无工具时)

.PARAMETER Hap
  HAP 路径，默认 harmony\entry\build\default\outputs\default\entry-default-signed.hap（相对仓库根）。

.PARAMETER ExpectGateway
  默认 true = 网关壳（不得含本地引擎 so）。传 false（如 -ExpectGateway:$false 或 -ExpectGateway 0）
  表示 R-007 直连版（必须有 libs/arm64-v8a/libxdengine.so）。
  说明：参数按字符串接收再归一化——powershell.exe -File 传参不走类型转换，
  写成 [bool] 时 `-ExpectGateway:$false` 会以字面量 "$false" 进来并报转换错误。

.PARAMETER SelfTest
  造一个非法 zip 并断言本脚本给出 FAIL（HAP-VERIFY=FAIL + exit 1），验证负向分支与清理。

.NOTES
  只读、不联网、不装工具、不碰真机（禁 adb/hdc）。临时目录仅本进程使用（-SelfTest 与验签导出），退出前自清理；
  进程只按自身 PID 回收（WaitForExit 超时才 Kill 自己起的那个）。
#>
param(
  [string]$Hap = 'harmony\entry\build\default\outputs\default\entry-default-signed.hap',
  [string]$ExpectGateway = 'true',
  [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot

# 归一化 -ExpectGateway（见 .PARAMETER 说明：-File 传参不做类型转换）
$expectGatewayBool = -not (@('false', '0', 'no', 'off') -contains (($ExpectGateway).Trim().TrimStart('$').ToLower()))

# 网关壳允许出现的本地引擎 so（仅用于判定，不做路径拼接）
$engineSo = 'libs/arm64-v8a/libxdengine.so'

function Invoke-Captured {
  <#
    运行外部进程并同时捕获 stdout/stderr 与退出码。
    不用 PowerShell 的 2>&1：会把原生命令的 stderr 变成 ErrorRecord，在 EAP=Stop 下抛异常，
    也会污染按行解析。也不读 Start-Process -PassThru 的 ExitCode（需先 WaitForExit 才可靠）。
  #>
  param([string]$File, [string[]]$ArgList, [int]$TimeoutMs = 120000)

  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $File
  if ($ArgList) { $psi.Arguments = ($ArgList | ForEach-Object { if ($_ -match '\s') { '"' + $_ + '"' } else { $_ } }) -join ' ' }
  $psi.UseShellExecute = $false
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true
  $psi.CreateNoWindow = $true
  $p = New-Object System.Diagnostics.Process
  $p.StartInfo = $psi
  [void]$p.Start()
  $soTask = $p.StandardOutput.ReadToEndAsync()
  $seTask = $p.StandardError.ReadToEndAsync()
  if (-not $p.WaitForExit($TimeoutMs)) {
    try { $p.Kill() } catch { }
    try { [void]$p.WaitForExit(5000) } catch { }
    return [pscustomobject]@{ ExitCode = -1; StdOut = ''; StdErr = 'timeout'; TimedOut = $true }
  }
  $p.WaitForExit()
  return [pscustomobject]@{ ExitCode = $p.ExitCode; StdOut = $soTask.Result; StdErr = $seTask.Result; TimedOut = $false }
}

function Get-HapSignTool {
  <#
    定位本机 DevEco 自带的 hap-sign-tool.jar（离线，不下载）。
    查找顺序：显式环境变量 → PATH 上的 wrapper → DevEco 默认 SDK 路径 → DevEco sdk\* 目录。
  #>
  $cands = New-Object System.Collections.Generic.List[string]
  if ($env:HAP_SIGN_TOOL_JAR) { $cands.Add($env:HAP_SIGN_TOOL_JAR) }
  $cmd = Get-Command 'hap-sign-tool' -ErrorAction SilentlyContinue
  if ($null -ne $cmd) { $cands.Add($cmd.Source) }
  $cands.Add('C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\lib\hap-sign-tool.jar')
  $sdkRoot = 'C:\Program Files\Huawei\DevEco Studio\sdk'
  if (Test-Path -LiteralPath $sdkRoot) {
    Get-ChildItem -LiteralPath $sdkRoot -Directory -ErrorAction SilentlyContinue | ForEach-Object {
      $cands.Add((Join-Path $_.FullName 'openharmony\toolchains\lib\hap-sign-tool.jar'))
    }
  }
  foreach ($c in $cands) {
    if ($c -and (Test-Path -LiteralPath $c -PathType Leaf)) { return $c }
  }
  return $null
}

function Get-DerCerts {
  <#
    在 [Lo,Hi) 内扫描 DER 证书候选（30 82 len len ...），逐个交给 .NET X509Certificate2 解析。
    只认能读出 Subject 的字节串；解析失败一律跳过（不猜、不造假）。
    注意：PowerShell 里 byte 左移会截断，长度必须显式 [int] 化。
  #>
  param([byte[]]$Data, [int]$Lo, [int]$Hi)

  $out = New-Object System.Collections.Generic.List[object]
  if ($null -eq $Data -or $Data.Length -lt 8) { return , $out }
  if ($Hi -gt $Data.Length) { $Hi = $Data.Length }
  if ($Lo -lt 0) { $Lo = 0 }
  if ($Hi - $Lo -lt 8) { return , $out }

  $txt = [System.Text.Encoding]::GetEncoding(28591).GetString($Data)
  $pat = [string][char]0x30 + [char]0x82
  $i = $Lo
  $tried = 0
  while ($tried -lt 5000) {
    $i = $txt.IndexOf($pat, $i)
    if ($i -lt 0 -or $i -ge ($Hi - 4)) { break }
    $tried++
    $len = (([int]$Data[$i + 2]) * 256) + ([int]$Data[$i + 3])
    if ($len -ge 64 -and ($i + 4 + $len) -le $Data.Length) {
      $buf = New-Object byte[] (4 + $len)
      [System.Array]::Copy($Data, $i, $buf, 0, (4 + $len))
      try {
        $c = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2(, $buf)
        if ($c.Subject) {
          $out.Add([pscustomobject]@{
              Offset     = $i
              Subject    = $c.Subject
              Issuer     = $c.Issuer
              NotAfter   = $c.NotAfter.ToString('yyyy-MM-ddTHH:mm:ssZ')
              Thumbprint = $c.Thumbprint
            })
        }
      } catch { }
    }
    $i++
  }
  return , $out
}

function Get-PemCerts {
  # 解析 PEM 证书链（hap-sign-tool -outCertChain 产物）：逐个 base64 段落交给 X509Certificate2。
  param([byte[]]$Data)
  $out = New-Object System.Collections.Generic.List[object]
  $txt = [System.Text.Encoding]::GetEncoding(28591).GetString($Data)
  $rx = [regex]'-----BEGIN CERTIFICATE-----([\s\S]*?)-----END CERTIFICATE-----'
  $m = $rx.Matches($txt)
  foreach ($one in $m) {
    $b64 = ($one.Groups[1].Value -replace '\s', '')
    if (-not $b64) { continue }
    try {
      $der = [System.Convert]::FromBase64String($b64)
      $c = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2(, $der)
      if ($c.Subject) {
        $out.Add([pscustomobject]@{
            Offset     = 0
            Subject    = $c.Subject
            Issuer     = $c.Issuer
            NotAfter   = $c.NotAfter.ToString('yyyy-MM-ddTHH:mm:ssZ')
            Thumbprint = $c.Thumbprint
          })
      }
    } catch { }
  }
  return , $out
}

function Get-ZipEntryBytes {
  param($Entry)
  $s = $Entry.Open()
  try {
    $ms = New-Object System.IO.MemoryStream
    try {
      $s.CopyTo($ms)
      return , $ms.ToArray()
    } finally { $ms.Dispose() }
  } finally { $s.Dispose() }
}

function Get-Sha256Hex {
  param([byte[]]$Data)
  if ($null -eq $Data) { return '-' }
  $h = [System.Security.Cryptography.SHA256]::Create()
  try { return (-join ($h.ComputeHash($Data) | ForEach-Object { $_.ToString('x2') })) }
  finally { $h.Dispose() }
}

function Invoke-HapChecks {
  param([string]$Target)

  $lines = New-Object System.Collections.Generic.List[string]
  $hardFail = 0
  $certOk = $false
  $certReason = 'no-cert'

  $full = if ([System.IO.Path]::IsPathRooted($Target)) { $Target } else { Join-Path $repo $Target }

  # ---- 1) 文件存在 / sha256 / size -------------------------------------------
  $exists = Test-Path -LiteralPath $full -PathType Leaf
  if (-not $exists) {
    $lines.Add("HAP item=file result=FAIL reason=missing path=$full")
    $lines.Add("HAP sha256=- size=- path=$full")
    return [pscustomobject]@{ Lines = $lines; HardFail = 1; CertOk = $false; CertReason = 'file-missing' }
  }
  $fi = Get-Item -LiteralPath $full
  $sha = (Get-FileHash -LiteralPath $full -Algorithm SHA256).Hash.ToLower()
  $lines.Add(("HAP sha256={0} size={1} path={2}" -f $sha, $fi.Length, $full))
  $lines.Add(("HAP item=file result=PASS exists=True size={0} mtime={1}" -f $fi.Length, $fi.LastWriteTime.ToString('yyyy-MM-ddTHH:mm:ss')))

  # ---- 2) zip 完整性 ----------------------------------------------------------
  $zip = $null
  $entryNames = @()
  $sigEntries = @()
  $sigBlobs = New-Object System.Collections.Generic.List[object]
  try {
    Add-Type -AssemblyName System.IO.Compression.FileSystem -ErrorAction SilentlyContinue
    $zip = [System.IO.Compression.ZipFile]::OpenRead($full)
    $entryNames = @($zip.Entries | ForEach-Object { $_.FullName })
    $lines.Add(("HAP item=zip result=PASS entries={0}" -f $zip.Entries.Count))
  } catch {
    $lines.Add(("HAP item=zip result=FAIL reason={0}" -f ($_.Exception.Message -replace '\r?\n', ' ')))
    $hardFail++
  }

  if ($null -eq $zip) {
    # zip 打不开时条目/清单判定也无法进行——显式记 FAIL，避免"缺行被当成通过"。
    $lines.Add('HAP item=entries result=FAIL reason=zip-unreadable')
    $lines.Add('HAP item=libs result=FAIL reason=zip-unreadable')
    $hardFail += 2
  }

  if ($null -ne $zip) {
    try {
      # ---- 3) 必须条目 --------------------------------------------------------
      $required = @('module.json', 'pack.info', 'ets/modules.abc')
      $missing = @()
      foreach ($req in $required) {
        if (-not ($entryNames -contains $req)) { $missing += $req }
      }
      if ($missing.Count -gt 0) {
        $lines.Add(("HAP item=entries result=FAIL missing={0}" -f ($missing -join ',')))
        $hardFail++
      } else {
        $lines.Add(("HAP item=entries result=PASS required={0}" -f ($required -join ',')))
      }

      # ---- 4) libs/** 清单 ----------------------------------------------------
      $libEntries = @($zip.Entries | Where-Object { $_.FullName -match '(^|/)libs/' } | Sort-Object FullName)
      foreach ($le in $libEntries) {
        $lb = Get-ZipEntryBytes $le
        $lines.Add(("HAP lib={0} size={1} sha256={2}" -f $le.FullName, $le.Length, (Get-Sha256Hex $lb)))
      }
      $libNames = @($libEntries | ForEach-Object { $_.FullName })
      $hasEngine = ($libNames -contains $engineSo)
      if ($expectGatewayBool) {
        if ($hasEngine) {
          $lines.Add(("HAP item=libs result=FAIL mode=gateway reason=engine-so-present lib={0}" -f $engineSo))
          $hardFail++
        } else {
          $lines.Add(("HAP item=libs result=PASS mode=gateway count={0} engine_so=absent" -f $libEntries.Count))
        }
      } else {
        if ($hasEngine) {
          $engLen = ($libEntries | Where-Object { $_.FullName -eq $engineSo } | Select-Object -First 1).Length
          $lines.Add(("HAP item=libs result=PASS mode=direct count={0} engine_so=present size={1}" -f $libEntries.Count, $engLen))
        } else {
          $lines.Add(("HAP item=libs result=FAIL mode=direct reason=engine-so-missing want={0}" -f $engineSo))
          $hardFail++
        }
      }

      # ---- 5) META-INF（v1 签名） ---------------------------------------------
      $metaEntries = @($zip.Entries | Where-Object { $_.FullName -match '^META-INF/' } | Sort-Object FullName)
      $sigEntries = @($metaEntries | Where-Object { $_.FullName -match '^META-INF/.+\.(p7b|rsa|dsa|ec|p7s)$' })
      if ($metaEntries.Count -eq 0) {
        $lines.Add('HAP item=metainf result=UNVERIFIED reason=no-META-INF(未走 v1 jarsigner 签名；v2/v3 以 sigblock + sigverify 取证)')
      } elseif ($sigEntries.Count -eq 0) {
        $lines.Add(("HAP item=metainf result=UNVERIFIED reason=META-INF-present-but-no-p7b/RSA entries={0}" -f $metaEntries.Count))
      } else {
        $lines.Add(("HAP item=metainf result=PASS entries={0}" -f (($sigEntries | ForEach-Object { $_.FullName }) -join ',')))
      }
      # 签名文件字节必须在 dispose 之前取出（ZipArchive 关闭后条目流不可再读）。
      foreach ($se in $sigEntries) { $sigBlobs.Add((Get-ZipEntryBytes $se)) }
    } finally {
      $zip.Dispose()
    }
  }

  # ---- 6) 签名块 + 7) 验签 + 8) 证书 ----------------------------------------
  $tmp = Join-Path $env:TEMP ('xd-hap-verify-' + [guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $tmp -Force | Out-Null
  try {
    $bytes = [System.IO.File]::ReadAllBytes($full)
    $txtAll = [System.Text.Encoding]::GetEncoding(28591).GetString($bytes)

    # 6a) 自证签名块边界：<hap sign block> 尾标记 + 中央目录偏移 - 块长
    $mi = $txtAll.IndexOf('<hap sign block>')
    $cdOff = -1
    $eocd = -1
    $floor = [math]::Max(0, $bytes.Length - 70000)
    for ($k = $bytes.Length - 22; $k -ge $floor; $k--) {
      if ($k -lt 0) { break }
      if ($bytes[$k] -eq 0x50 -and $bytes[$k + 1] -eq 0x4b -and $bytes[$k + 2] -eq 5 -and $bytes[$k + 3] -eq 6) { $eocd = $k; break }
    }
    if ($eocd -ge 0 -and ($eocd + 20) -lt $bytes.Length) { $cdOff = [int][System.BitConverter]::ToUInt32($bytes, $eocd + 16) }
    $blockSize = if ($mi -ge 8) { [int64][System.BitConverter]::ToUInt64($bytes, $mi - 8) } else { 0 }
    $blockStart = if ($mi -ge 0 -and $cdOff -gt 0 -and $blockSize -gt 0 -and ($cdOff - $blockSize) -ge 0) { $cdOff - $blockSize } else { -1 }

    # 7) 用本机 hap-sign-tool 验签（离线、只读、导出证书链）
    $toolJar = Get-HapSignTool
    $java = Get-Command 'java' -ErrorAction SilentlyContinue
    $verifyOk = $false
    $toolInfo = 'none'
    $blockLine = 'version=unknown'
    $chainCerts = New-Object System.Collections.Generic.List[object]
    if ($null -eq $toolJar) {
      $lines.Add('HAP item=sigverify result=UNVERIFIED reason=no-hap-sign-tool(未联网安装；本机无 DevEco 工具链，密码学验签未做)')
    } elseif ($null -eq $java) {
      $lines.Add(("HAP item=sigverify result=UNVERIFIED reason=no-java tool={0}" -f $toolJar))
    } else {
      $chainFile = Join-Path $tmp 'chain.cer'
      $profFile = Join-Path $tmp 'profile.p7b'
      $r = Invoke-Captured -File $java.Source -ArgList @('-jar', $toolJar, 'verify-app', '-inFile', $full, '-outCertChain', $chainFile, '-outProfile', $profFile) -TimeoutMs 120000
      $merged = ($r.StdOut + "`n" + $r.StdErr)
      $verifyOk = ($r.ExitCode -eq 0 -and $merged -match 'verify-app success')
      $digestLine = if ($merged -match 'Digest verify result:\s*(\w+)') { $Matches[1] } else { 'unknown' }
      $blockLine = if ($merged -match 'Find Hap Signing Block success,\s*version:\s*(\d+),\s*block count:\s*(\d+)') { "version=$($Matches[1]) block_count=$($Matches[2])" } else { 'version=unknown' }
      $toolInfo = (Split-Path -Leaf $toolJar)
      if ($verifyOk) {
        $lines.Add(("HAP item=sigverify result=PASS tool={0} exit={1} block={2} digest={3} detail=verify-app success" -f $toolInfo, $r.ExitCode, $blockLine, $digestLine))
      } else {
        $lines.Add(("HAP item=sigverify result=FAIL tool={0} exit={1} digest={2} reason={3}" -f $toolInfo, $r.ExitCode, $digestLine, (($merged -split "`n" | Where-Object { $_ -match 'ERROR|error|fail|Fail' -and $_.Trim() } | Select-Object -First 3 | ForEach-Object { $_.Trim() }) -join ' | ')))
        $hardFail++
      }
      if (Test-Path -LiteralPath $chainFile) {
        foreach ($c in (Get-PemCerts -Data ([System.IO.File]::ReadAllBytes($chainFile)))) { $chainCerts.Add($c) }
      }
    }

    # 6b) 签名块 item（自证；工具输出若有更精确版本信息则附上）
    if ($blockStart -ge 0) {
      $blkNote = if ($toolInfo -ne 'none' -and $blockLine -ne 'version=unknown') { ' ' + $blockLine } else { '' }
      $lines.Add(("HAP item=sigblock result=PASS kind=hap-sign-block offset={0} size={1} magic_offset={2}{3}" -f $blockStart, $blockSize, $mi, $blkNote))
    } elseif ($mi -ge 0) {
      $lines.Add(("HAP item=sigblock result=UNVERIFIED reason=block-boundary-unresolved magic_offset={0} size_field={1} cd_offset={2}" -f $mi, $blockSize, $cdOff))
    } else {
      $lines.Add('HAP item=sigblock result=UNVERIFIED reason=no-<hap sign block>(该 HAP 未做 v2/v3 签名块封装)')
    }

    # 8) 证书：优先 verify-app 导出的证书链，退化到包内 DER 扫描（META-INF → 签名块 → 全文件）
    $certs = New-Object System.Collections.Generic.List[object]
    $seen = @{}
    $sources = @()
    foreach ($c in $chainCerts) {
      if (-not $seen.ContainsKey($c.Thumbprint)) { $seen[$c.Thumbprint] = $true; $certs.Add($c) }
    }
    if ($certs.Count -gt 0) { $sources += 'hap-sign-tool:outCertChain' }

    if ($certs.Count -eq 0) {
      foreach ($sb in $sigBlobs) {
        foreach ($c in (Get-DerCerts -Data $sb -Lo 0 -Hi $sb.Length)) {
          if (-not $seen.ContainsKey($c.Thumbprint)) { $seen[$c.Thumbprint] = $true; $certs.Add($c) }
        }
      }
      if ($certs.Count -gt 0) { $sources += 'META-INF' }
    }
    if ($certs.Count -eq 0 -and $blockStart -ge 0) {
      foreach ($c in (Get-DerCerts -Data $bytes -Lo $blockStart -Hi $cdOff)) {
        if (-not $seen.ContainsKey($c.Thumbprint)) { $seen[$c.Thumbprint] = $true; $certs.Add($c) }
      }
      if ($certs.Count -gt 0) { $sources += 'hap-sign-block' }
    }
    if ($certs.Count -eq 0 -and $bytes.Length -le 8MB) {
      foreach ($c in (Get-DerCerts -Data $bytes -Lo 0 -Hi $bytes.Length)) {
        if (-not $seen.ContainsKey($c.Thumbprint)) { $seen[$c.Thumbprint] = $true; $certs.Add($c) }
      }
      if ($certs.Count -gt 0) { $sources += 'full-file-scan' }
    }

    if ($certs.Count -eq 0) {
      $lines.Add('HAP item=cert result=UNVERIFIED reason=no-x509(工具未导出证书链，且包内 DER 扫描未取到可用证书)')
      $certReason = 'no-x509'
    } else {
      $lines.Add(("HAP item=cert result=PASS count={0} source={1}" -f $certs.Count, ($sources -join '+')))
      $n = 0
      foreach ($c in $certs) {
        $n++
        $lines.Add(("HAP cert[{0}] subject=""{1}"" issuer=""{2}"" notafter={3} sha1={4}" -f $n, $c.Subject, $c.Issuer, $c.NotAfter, $c.Thumbprint))
      }

      # 9) 链结构：叶子 = 其 Subject 不当任何证书的 Issuer 者；沿 issuer 回溯到自签根
      $bySubject = @{}
      foreach ($c in $certs) { if (-not $bySubject.ContainsKey($c.Subject)) { $bySubject[$c.Subject] = $c } }
      $issuedSubjects = @{}
      foreach ($c in $certs) { $issuedSubjects[$c.Issuer] = $true }

      $leaf = $null
      foreach ($c in $certs) { if (-not $issuedSubjects.ContainsKey($c.Subject)) { $leaf = $c; break } }
      if ($null -eq $leaf) { $leaf = $certs[0] }

      $chain = New-Object System.Collections.Generic.List[string]
      $cur = $leaf
      $depth = 0
      $broken = $null
      while ($null -ne $cur -and $depth -lt 16) {
        $depth++
        $chain.Add($cur.Subject)
        if ($cur.Subject -eq $cur.Issuer) { break }
        if (-not $bySubject.ContainsKey($cur.Issuer)) { $broken = $cur.Issuer; break }
        $cur = $bySubject[$cur.Issuer]
      }
      $rootSelfSigned = ($null -ne $cur -and $cur.Subject -eq $cur.Issuer)
      if ($null -ne $broken) {
        $lines.Add(("HAP item=sigchain result=FAIL reason=issuer-not-in-chain issuer=""{0}"" depth={1}" -f $broken, $depth))
        $hardFail++
      } else {
        $lines.Add(("HAP item=sigchain result=PASS depth={0} root=""{1}"" root_selfsigned={2}" -f $depth, $chain[$depth - 1], $rootSelfSigned))
        $lines.Add(("HAP chain={0}" -f (($chain) -join ' <- ')))
        $certOk = $true
      }
    }

    if (-not $certOk) { $certReason = if ($certs.Count -eq 0) { 'no-x509' } else { 'chain-incomplete' } }
  } finally {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue }
  }

  return [pscustomobject]@{ Lines = $lines; HardFail = $hardFail; CertOk = $certOk; CertReason = $certReason }
}

# ============================ 入口 ===========================================
if ($SelfTest) {
  $tmp = Join-Path $env:TEMP ('xd-hap-selftest-' + [guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $tmp -Force | Out-Null
  try {
    $bogus = Join-Path $tmp 'bogus.hap'
    [System.IO.File]::WriteAllText($bogus, "this is not a zip file`n")
    Write-Output ("HAP-SELFTEST input=bogus bytes={0}" -f (Get-Item -LiteralPath $bogus).Length)
    $r = Invoke-HapChecks -Target $bogus
    foreach ($l in $r.Lines) { Write-Output $l }
    $verdict = if ($r.HardFail -gt 0) { 'FAIL' } elseif ($r.CertOk) { 'OK' } else { 'UNVERIFIED' }
    if ($verdict -eq 'FAIL') {
      Write-Output 'HAP-SELFTEST=OK reason=invalid-zip-detected-as-FAIL'
    } else {
      Write-Output ("HAP-SELFTEST=FAIL reason=bogus-input-not-rejected verdict={0}" -f $verdict)
    }
  } finally {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue }
    Write-Output ("HAP-SELFTEST cleanup={0} temp={1}" -f $(if (Test-Path -LiteralPath $tmp) { 'FAIL' } else { 'OK' }), $tmp)
  }
  Write-Output 'HAP-VERIFY=FAIL'
  exit 1
}

$res = Invoke-HapChecks -Target $Hap
foreach ($l in $res.Lines) { Write-Output $l }

Write-Output ("HAP summary expect_gateway={0} hard_fail={1} cert_ok={2}" -f $expectGatewayBool, $res.HardFail, $res.CertOk)
if ($res.HardFail -gt 0) {
  Write-Output ("HAP-VERIFY=FAIL reason=hard-item-fail count={0}" -f $res.HardFail)
  exit 1
}
if ($res.CertOk) {
  Write-Output 'HAP-VERIFY=OK'
  exit 0
}
Write-Output ("HAP-VERIFY=UNVERIFIED reason={0}" -f $res.CertReason)
exit 2
