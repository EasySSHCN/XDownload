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
function Tap([byte]$vk){ [T]::keybd_event($vk,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 40; [T]::keybd_event($vk,0,2,[UIntPtr]::Zero); Start-Sleep -Milliseconds 120 }
function Combo([byte]$mod,[byte]$vk){ [T]::keybd_event($mod,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 60; [T]::keybd_event($vk,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 40; [T]::keybd_event($vk,0,2,[UIntPtr]::Zero); [T]::keybd_event($mod,0,2,[UIntPtr]::Zero); Start-Sleep -Milliseconds 150 }
function Enter-Key{ Tap 0x0D }

# focus remote desktop
Add-Type -TypeDefinition 'using System;using System.Runtime.InteropServices;public class M{[DllImport("user32.dll")]public static extern bool SetCursorPos(int x,int y);[DllImport("user32.dll")]public static extern void mouse_event(uint f,uint dx,uint dy,uint d,UIntPtr e);}'
[M]::SetCursorPos(400,300); Start-Sleep -Milliseconds 100
[M]::mouse_event(2,0,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 60
[M]::mouse_event(4,0,0,0,[UIntPtr]::Zero); Start-Sleep -Milliseconds 300

Combo 0x5B 0x52   # Win+R
Start-Sleep -Seconds 2
Type-Str 'powershell'
Enter-Key
Start-Sleep -Seconds 8
Type-Str 'net use X: \\tsclient\B'
Enter-Key
Start-Sleep -Seconds 4
Type-Str 'powershell -NoProfile -ExecutionPolicy Bypass -File X:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\docs\chd-release-v1420\probe2.ps1'
Enter-Key
'TYPED-ALL'
