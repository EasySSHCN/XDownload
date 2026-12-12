$ErrorActionPreference='Continue'
$port=8899
$len=2097152
$listener=New-Object System.Net.Sockets.TcpListener([System.Net.IPAddress]::Loopback,$port)
$listener.Start()
Write-Output ("LISTEN 127.0.0.1:{0} len={1} at {2}" -f $port,$len,(Get-Date -Format 'HH:mm:ss'))
$buf=New-Object byte[] 65536
for($i=0;$i -lt $buf.Length;$i++){ $buf[$i]=65 }
while($true){
  $client=$listener.AcceptTcpClient()
  $stream=$client.GetStream()
  $stream.ReadTimeout=5000
  $hdr=New-Object byte[] 4096
  try{ [void]$stream.Read($hdr,0,$hdr.Length) }catch{}
  $resp="HTTP/1.1 200 OK`r`nContent-Type: application/octet-stream`r`nContent-Length: $len`r`nAccept-Ranges: none`r`nConnection: keep-alive`r`n`r`n"
  $rb=[Text.Encoding]::ASCII.GetBytes($resp)
  $stream.Write($rb,0,$rb.Length)
  $sent=0
  while($sent -lt $len){
    $n=[Math]::Min($buf.Length,$len-$sent)
    $stream.Write($buf,0,$n)
    $sent+=$n
  }
  $stream.Flush()
  Write-Output ("SERVED {0} bytes at {1} - holding connection" -f $sent,(Get-Date -Format 'HH:mm:ss'))
  Start-Sleep -Seconds 180
  try{ $client.Close() }catch{}
  Write-Output ("CLOSED at {0}" -f (Get-Date -Format 'HH:mm:ss'))
}
