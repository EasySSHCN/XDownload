Add-Type -TypeDefinition 'using System;using System.Runtime.InteropServices;public class T{[DllImport("user32.dll")]public static extern void keybd_event(byte vk,byte sc,uint f,UIntPtr e);[DllImport("user32.dll")]public static extern short VkKeyScanW(char c);}'
function Type-Str([string]$s){
 foreach($ch in $s.ToCharArray()){
   $r=[T]::VkKeyScanW($ch)
   if($r -eq -1){continue}
   $vk=[byte]($r -band 0xFF); $sh=[byte](($r -shr 8) -band 0xFF)
   if($sh -band 1){[T]::keybd_event(0x10,0,0,[UIntPtr]::Zero)}
   [T]::keybd_event($vk,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 15
   [T]::keybd_event($vk,0,2,[UIntPtr]::Zero)
   if($sh -band 1){[T]::keybd_event(0x10,0,2,[UIntPtr]::Zero)}
   Start-Sleep -Milliseconds 25
 }
}
function Enter-Key{
 [T]::keybd_event(0x0D,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 50; [T]::keybd_event(0x0D,0,2,[UIntPtr]::Zero)
}
Type-Str 'net use X: \\tsclient\B'
Enter-Key
Start-Sleep -Seconds 3
Type-Str 'powershell -NoProfile -ExecutionPolicy Bypass -File X:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\chd-smoke-20261213\probe1.ps1'
Enter-Key
'typed-all'
