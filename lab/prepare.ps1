# Runs with all rights, at the end of the installation of Windows.
. C:\OEM\say.ps1
Say "prepare: $(whoami), $((Get-CimInstance Win32_OperatingSystem).Caption)"
$pol = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'
Set-ItemProperty $pol EnableLUA 1
Set-ItemProperty $pol ConsentPromptBehaviorAdmin 5
Set-ItemProperty $pol PromptOnSecureDesktop 1
$setup = (Get-Item C:\OEM\network-mesh-setup-*.exe).FullName
Start-Process -Wait $setup /S
$ps = 'powershell.exe'; $me = whoami
$always = New-ScheduledTaskSettingsSet -ExecutionTimeLimit 0
# One as the system, with all rights, and one as the user at the screen.
Register-ScheduledTask nm-system -User SYSTEM -RunLevel Highest -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings $always -Action (New-ScheduledTaskAction -Execute $ps -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\system.ps1') | Out-Null
Register-ScheduledTask nm-user -Principal (New-ScheduledTaskPrincipal -UserId $me -LogonType Interactive -RunLevel Limited) -Settings $always -Action (New-ScheduledTaskAction -Execute $ps -Argument '-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File C:\OEM\user.ps1') | Out-Null
$wl = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
Set-ItemProperty $wl AutoAdminLogon '1'
Set-ItemProperty $wl DefaultUserName $env:USERNAME
Set-ItemProperty $wl DefaultPassword 'admin'
Set-ItemProperty $wl DefaultDomainName $env:COMPUTERNAME
Remove-ItemProperty $wl AutoLogonCount -ErrorAction SilentlyContinue
Say "Start menu: $((Get-ChildItem 'C:\ProgramData\Microsoft\Windows\Start Menu\Programs\*etmost*').Name -join ', ')"
Say restart
shutdown /r /t 5
