Add-Type -TypeDefinition 'using System;using System.Runtime.InteropServices;public class M6{[DllImport("user32.dll")]public static extern bool SetCursorPos(int x,int y);[DllImport("user32.dll")]public static extern void mouse_event(uint f,uint dx,uint dy,uint d,UIntPtr e);[DllImport("user32.dll")]public static extern void keybd_event(byte vk,byte sc,uint f,UIntPtr e);[DllImport("user32.dll")]public static extern short VkKeyScanW(char c);}'
function Type-Str([string]$s){
 foreach($ch in $s.ToCharArray()){
   $r=[M6]::VkKeyScanW($ch)
   if($r -eq -1){continue}
   $vk=[byte]($r -band 0xFF); $sh=[byte](($r -shr 8) -band 0xFF)
   if($sh -band 1){[M6]::keybd_event(0x10,0,0,[UIntPtr]::Zero)}
   [M6]::keybd_event($vk,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 15
   [M6]::keybd_event($vk,0,2,[UIntPtr]::Zero)
   if($sh -band 1){[M6]::keybd_event(0x10,0,2,[UIntPtr]::Zero)}
   Start-Sleep -Milliseconds 25
 }
}
function Enter-Key{
 [M6]::keybd_event(0x0D,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 50; [M6]::keybd_event(0x0D,0,2,[UIntPtr]::Zero)
}
[M6]::SetCursorPos(1500,700); Start-Sleep -Milliseconds 300
[M6]::mouse_event(2,0,0,0,[UIntPtr]::Zero); [M6]::mouse_event(4,0,0,0,[UIntPtr]::Zero)
Start-Sleep -Milliseconds 600
[M6]::keybd_event(0x5B,0,0,[UIntPtr]::Zero); [M6]::keybd_event(0x52,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 100
[M6]::keybd_event(0x52,0,2,[UIntPtr]::Zero); [M6]::keybd_event(0x5B,0,2,[UIntPtr]::Zero)
Start-Sleep -Milliseconds 1500
Type-Str 'powershell -NoProfile -ExecutionPolicy Bypass -File X:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\chd-smoke-20261213\cleanup.ps1'
Enter-Key
'done'
