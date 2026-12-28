# Experiment only: Windows stops with a blue screen, at a known moment of a test.
param([string]$after)
while (-not (Select-String -Quiet -Path C:\nm\trace.log -Pattern $after)) { Start-Sleep 1 }
Start-Sleep 3
Add-Type -Namespace N -Name P -MemberDefinition '[DllImport("ntdll.dll")] public static extern int RtlSetProcessIsCritical(bool on, IntPtr old, bool c);'
[Diagnostics.Process]::EnterDebugMode()
"$([DateTime]::UtcNow.ToString('HH:mm:ss.fff')) blue screen on purpose: $([N.P]::RtlSetProcessIsCritical($true, [IntPtr]::Zero, $false))" | Add-Content C:\nm\watch.log
Start-Sleep 2
Stop-Process -Id $PID -Force
