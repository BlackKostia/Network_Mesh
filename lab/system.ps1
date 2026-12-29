# As the system at each start of Windows: the next step, then a restart.
. C:\OEM\say.ps1
$file = 'C:\OEM\step.txt'; $exe = 'C:\Program Files\Network_Mesh\network-mesh.exe'
$step = if (Test-Path $file) { [int](Get-Content $file) } else { 0 }
function Fail($t) { Say "FAIL $t"; Say failed done; exit }
function Test-Web { foreach ($u in 'http://1.1.1.1/', 'https://github.com/') { curl.exe -s -o NUL -m 5 $u; if ($LASTEXITCODE -eq 0) { return $true } }; $false }
function Check($what, $want) {
  $got = $false
  # Closed has to stay so, and right after a start the network may need a moment.
  foreach ($i in 1..6) { if (Test-Web) { $got = $true; break }; Start-Sleep 3 }
  Say "${what}: $(if ($got) { 'open' } else { 'closed' })"
  if ($got -ne $want) { Fail "$what, filters: $(Left)" }
}
function Left {
  $all = @(netsh wfp show filters file=- | Select-String 'Network_Mesh')
  $n = @($all | Select-String 'Network_Mesh protection').Count
  Say "names: $(($all | ForEach-Object { $_.Line.Trim() } | Sort-Object -Unique) -join '; ')"
  netsh wfp show boottimepolicy file=C:\OEM\boot.xml | Out-Null
  $b = @(Select-String -Path C:\OEM\boot.xml -Pattern '3c103' ).Count
  "$n now, $b at the start, services: $((Get-Service NetworkMeshLock, NetworkMeshNet -ErrorAction SilentlyContinue).Name -join ' ')"
}
function Again($next) { "$next" | Set-Content $file; Say "restart to step $next"; Start-Sleep 2; shutdown /r /t 0; exit }
function Protect {
  $dir = New-Item -Force -ItemType Directory 'C:\Program Files\Network_Mesh\t'
  "[Interface]`nPrivateKey = $([Convert]::ToBase64String([byte[]](1..32)))`nAddress = 10.74.0.1/24`n[Peer]`nPublicKey = $([Convert]::ToBase64String([byte[]](33..64)))`nAllowedIPs = 0.0.0.0/0`nEndpoint = 192.0.2.1:51820" | Set-Content C:\OEM\nm-way.conf
  foreach ($a in @('vpn', 'add', 'C:\OEM\nm-way.conf'), @('lock', 'set', 'wg:nm-way', '""')) { $p = Start-Process -PassThru -Wait $exe (@('helper') + $a); Say "$a -> $($p.ExitCode) $((Get-ItemProperty HKLM:\Software\Network_Mesh).Error)" }
}
function Break-It { Stop-Process -Name network-mesh -Force -ErrorAction SilentlyContinue; Start-Sleep 1; 'broken' | Set-Content $exe }
Say "step $step, last start $((Get-CimInstance Win32_OperatingSystem).LastBootUpTime)"
# Many plain restarts, with the protection on or without it: does Windows always come back?
$mode = (Get-Content C:\OEM\mode.txt).Trim()
if ($mode -ne 'steps') {
  if ($step -eq 0 -and $mode -eq 'on') { Protect; Check 'the protection is on' $false }
  if ($step -ge 30) { Say (Left); Say ok done; exit }
  Start-Sleep 10; Again ($step + 1)
}
switch ($step) {
  0 { Check 'at first' $true; Protect; Check 'the protection is on' $false; Say (Left); Again 1 }
  1 { Check 'after a restart' $false
      if ((Get-Service NetworkMeshLock).Status -ne 'Running') { Fail 'the service does not run' }
      Break-It; Again 2 }
  2 { Check 'after a restart with a broken program' $false; Say (Left)
      foreach ($i in 1..60) { if ((quser 2>&1) -match 'console') { break }; Start-Sleep 2 }
      Start-Sleep 25
      # A no to Windows changes nothing.
      foreach ($yes in $false, $true) {
        Start-ScheduledTask nm-user; Start-Sleep 12
        Say "ask-$yes" picture; Say 'alt y' key; Start-Sleep 8
        if (-not (Get-Process consent -ErrorAction SilentlyContinue)) { Fail 'Windows does not ask' }
        Say "windows-$yes" picture; Say $(if ($yes) { 'alt y' } else { 'esc' }) key; Start-Sleep 20
        Say "result-$yes" picture
        Check "the answer to Windows was $yes" $yes
        if ($yes) { Say 'ret' key }
      }
      $l = Left; Say $l; if ($l -notmatch '^0 now, 0 at the start, services: $') { Fail 'something is left' }
      Again 3 }
  3 { Check 'after one more restart' $true
      $l = Left; Say $l; if ($l -notmatch '^0 now, 0 at the start, services: $') { Fail 'something is left' }
      # Removing a broken program opens the internet too.
      Start-Process -Wait (Get-Item C:\OEM\network-mesh-setup-*.exe).FullName /S
      Protect; Check 'on again' $false; Break-It
      Start-Process -Wait 'C:\Program Files\Network_Mesh\uninstall.exe' '/S _?=C:\Program Files\Network_Mesh'
      Check 'without the broken program' $true
      $l = Left; Say $l; if ($l -notmatch '^0 now, 0 at the start, services: ') { Fail 'something is left' }
      if (Get-ChildItem 'C:\ProgramData\Microsoft\Windows\Start Menu\Programs\*etmost*') { Fail 'a shortcut is left' }
      Again 4 }
  4 { Check 'after the last restart' $true; Say ok done }
}
