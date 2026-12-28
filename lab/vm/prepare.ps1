. C:\OEM\say.ps1
[Net.ServicePointManager]::SecurityProtocol = 'Tls12'
Say "prepare: $((Get-CimInstance Win32_OperatingSystem).Caption) $([Environment]::OSVersion.Version)"
mkdir C:\nm -Force | Out-Null
$k = 'HKLM:\SYSTEM\CurrentControlSet\Control\CrashControl'
Set-ItemProperty $k AutoReboot 1; Set-ItemProperty $k CrashDumpEnabled 3
Set-NetFirewallProfile -All -Enabled True -DefaultInboundAction Block
$dir = 'C:\Program Files\Network_Mesh'
Start-Process -Wait (Get-Item C:\OEM\network-mesh-setup-*.exe).FullName /S
iex ((New-Object Net.WebClient).DownloadString('https://community.chocolatey.org/install.ps1')) | Out-Null
Say ((& C:\ProgramData\chocolatey\bin\choco.exe install wireguard -y --no-progress | Select-Object -Last 2) -join "`n")
$s = New-ScheduledTaskSettingsSet -ExecutionTimeLimit 0 -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask nm-boot -User SYSTEM -RunLevel Highest -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings $s -Action (New-ScheduledTaskAction -Execute powershell.exe -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\boot.ps1') | Out-Null
foreach ($m in 'rounds', 'tell') {
  Register-ScheduledTask "nm-$m" -User (whoami) -RunLevel Highest -Settings $s -Action (New-ScheduledTaskAction -Execute powershell.exe -Argument "-NoProfile -ExecutionPolicy Bypass -File C:\OEM\$m.ps1") | Out-Null
  Start-ScheduledTask "nm-$m"
}
Say "started: $((Get-ScheduledTask nm-* | ForEach-Object { "$($_.TaskName) $($_.State)" }) -join ', ')"
