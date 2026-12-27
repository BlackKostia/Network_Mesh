# Runs with all rights, at the end of the installation of Windows.
. C:\OEM\say.ps1
Say "prepare: $(whoami), $((Get-CimInstance Win32_OperatingSystem).Caption)"
$pol = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'
Say "EnableLUA was $((Get-ItemProperty $pol).EnableLUA), consent $((Get-ItemProperty $pol).ConsentPromptBehaviorAdmin)"
Set-ItemProperty $pol EnableLUA 1
Set-ItemProperty $pol ConsentPromptBehaviorAdmin 5
Set-ItemProperty $pol PromptOnSecureDesktop 1
$setup = (Get-Item C:\OEM\network-mesh-setup-*.exe).FullName
Start-Process -Wait $setup /S
$dir = 'C:\Program Files\Network_Mesh'
Copy-Item C:\OEM\real.test.exe "$dir\real.test.exe"
Say ((sc.exe qc NetworkMeshQuiet) -join "`n")
Say ((sc.exe sdshow NetworkMeshQuiet) -join "`n")
# Whoever wants the questions keeps them after an update.
$exe = "$dir\network-mesh.exe"
function Quiet { [bool](Get-Service NetworkMeshQuiet -ErrorAction SilentlyContinue) }
Start-Process -Wait $exe 'helper quiet off'; $a = Quiet
Start-Process -Wait $setup /S; $b = Quiet
Start-Process -Wait $exe 'helper quiet on'; $c = Quiet
Say "service after off: $a, after an update: $b, after on: $c (False False True)"
if ($a -or $b -or -not $c) { Say failed done }
New-Item -Force -ItemType Directory 'C:\Program Files\OpenVPN\config' | Out-Null
'client' | Set-Content 'C:\Program Files\OpenVPN\config\nm-other.ovpn'
$pw = ConvertTo-SecureString 'Plain-User1' -AsPlainText -Force
New-LocalUser plain -Password $pw | Out-Null
Add-LocalGroupMember -SID S-1-5-32-545 -Member plain
[Environment]::SetEnvironmentVariable('NM_QUIET', 'refuse', 'Machine') # the other user gets no variables from us
$ps = 'powershell.exe'
Register-ScheduledTask nm-watch -User SYSTEM -RunLevel Highest -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings (New-ScheduledTaskSettingsSet -ExecutionTimeLimit 0) -Action (New-ScheduledTaskAction -Execute $ps -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\watch.ps1') | Out-Null
$me = whoami
Register-ScheduledTask nm-test -Principal (New-ScheduledTaskPrincipal -UserId $me -LogonType Interactive -RunLevel Limited) -Trigger (New-ScheduledTaskTrigger -AtLogOn -User $me) -Settings (New-ScheduledTaskSettingsSet -ExecutionTimeLimit 0) -Action (New-ScheduledTaskAction -Execute $ps -Argument '-NoProfile -ExecutionPolicy Bypass -File C:\OEM\test.ps1') | Out-Null
$wl = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
Set-ItemProperty $wl AutoAdminLogon '1'
Set-ItemProperty $wl DefaultUserName $env:USERNAME
Set-ItemProperty $wl DefaultPassword 'admin'
Set-ItemProperty $wl DefaultDomainName $env:COMPUTERNAME
Remove-ItemProperty $wl AutoLogonCount -ErrorAction SilentlyContinue
Say 'restart'
shutdown /r /t 5
