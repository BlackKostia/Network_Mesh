# Experiment only: tells GitHub what a machine did last, also after a crash.
param([string]$mode)
$ErrorActionPreference = 'Continue'
$c = Get-Content C:\nm\config.json | ConvertFrom-Json
[Net.ServicePointManager]::SecurityProtocol = 'Tls12'
function Say($title, $text) {
  if ($text.Length -gt 60000) { $text = $text.Substring($text.Length - 60000) }
  $id = Get-Content C:\nm\id -ErrorAction SilentlyContinue
  $body = @{ name = "lab $($c.name)"; head_sha = $c.sha; status = 'completed'; conclusion = 'neutral'; output = @{ title = $title; summary = $title; text = '```' + "`n" + $text + "`n" + '```' } }
  $h = @{ Authorization = "Bearer $($c.token)"; Accept = 'application/vnd.github+json' }
  $u = "https://api.github.com/repos/$($c.repo)/check-runs"
  try {
    $b = [Text.Encoding]::UTF8.GetBytes(($body | ConvertTo-Json -Depth 5))
    if ($id) { $null = Invoke-RestMethod -UseBasicParsing -TimeoutSec 15 -Method Patch -Uri "$u/$id" -Headers $h -Body $b }
    else { (Invoke-RestMethod -UseBasicParsing -TimeoutSec 15 -Method Post -Uri $u -Headers $h -Body $b).id | Set-Content C:\nm\id }
    return $true
  } catch { "$(Get-Date -f o) say: $_" | Add-Content C:\nm\watch.log; return $false }
}
function Web { $t = New-Object Net.Sockets.TcpClient; try { return $t.ConnectAsync('api.github.com', 443).Wait(3000) -and $t.Connected } catch { return $false } finally { $t.Close() } }
function Tail($n) { (Get-Content C:\nm\trace.log -Tail $n -ErrorAction SilentlyContinue) -join "`n" }
function State {
  @("now $([DateTime]::UtcNow.ToString('HH:mm:ss'))", (ipconfig /all), (route print -4),
    (Get-Service NetworkMesh*, WireGuard* | Format-Table Name, Status, StartType -AutoSize),
    (Get-NetAdapter -IncludeHidden | Format-Table Name, InterfaceDescription, Status -AutoSize),
    (Get-Process | Sort-Object CPU -Descending | Select-Object -First 15 | Format-Table Name, Id, CPU, Responding -AutoSize),
    (Get-WinEvent -LogName System -MaxEvents 40 | Format-Table TimeCreated, Id, ProviderName, Message -Wrap)) | Out-String -Width 200
}
if ($mode -eq 'watch') {
  $long = @(); $bad = 0; $told = [DateTime]::MinValue
  while ($true) {
    if (Web) { if ($bad -gt 5) { $long += "$([DateTime]::UtcNow.ToString('HH:mm:ss')):$bad" }; $bad = 0 } else { $bad++ }
    "$([DateTime]::UtcNow.ToString('HH:mm:ss.fff')) web bad=$bad" | Add-Content C:\nm\watch.log
    if ($bad -eq 0 -and ([DateTime]::UtcNow - $told).TotalSeconds -gt 90) { $told = [DateTime]::UtcNow; $null = Say 'running' ((Tail 70) + "`n--- runner`n" + (Get-Process Runner.*, *.test -ErrorAction SilentlyContinue | Format-Table Name, Id, CPU, StartTime | Out-String) + (Get-Content C:\freed.log -Raw -ErrorAction SilentlyContinue) + "`n--- longest times without the web, x4 s`n" + ($long -join ' ')) }
    if ($bad -eq 30) { netsh wfp show filters file=C:\nm\filters.xml | Out-Null; State | Set-Content C:\nm\state1.txt }
    if ($bad -ge 170) { State | Set-Content C:\nm\state2.txt; "watchdog restarts at $([DateTime]::UtcNow)" | Add-Content C:\nm\watch.log; Restart-Computer -Force; Start-Sleep 600 }
    Start-Sleep 4
  }
}
# After a start of Windows.
if (-not (Test-Path C:\nm\trace.log)) { exit }
"$([DateTime]::UtcNow.ToString('HH:mm:ss.fff')) Windows has started" | Add-Content C:\nm\watch.log
# The networks of the test start with Windows and take the whole internet.
Start-Process 'C:\Program Files\Network_Mesh\network-mesh.exe' @('helper', 'lock', 'set')
foreach ($i in 1..3) {
  Get-Service 'WireGuardTunnel$nm-*', 'NetworkMeshWireGuard$nm-*' -ErrorAction SilentlyContinue | ForEach-Object { sc.exe config $_.Name start= disabled | Out-Null; Stop-Service -Force -NoWait $_.Name }
  Start-Sleep 5
}
$ev = Get-WinEvent -FilterHashtable @{ LogName = 'System'; Id = 41, 1001, 6008, 1074, 6005, 161 } -MaxEvents 15 -ErrorAction SilentlyContinue | Format-Table TimeCreated, Id, ProviderName, Message -Wrap | Out-String -Width 220
$dumps = @(Get-Item C:\Windows\Minidump\*.dmp, C:\Windows\MEMORY.DMP -ErrorAction SilentlyContinue)
$text = "started again at $([DateTime]::UtcNow.ToString('HH:mm:ss'))`n--- trace`n$(Tail 90)`n--- watch`n$((Get-Content C:\nm\watch.log -Tail 45) -join "`n")`n--- events`n$ev`n--- dumps`n$($dumps | Format-Table FullName, Length, LastWriteTime | Out-String)`n--- freed`n$(Get-Content C:\freed.log -Raw -ErrorAction SilentlyContinue)`n--- filters of ours`n$((Select-String -Path C:\nm\filters.xml -Pattern 'Network_Mesh|WireGuard' -ErrorAction SilentlyContinue | Select-Object -First 40 | ForEach-Object { $_.Line.Trim() }) -join "`n")`n--- state while off`n$(Get-Content C:\nm\state1.txt -Raw -ErrorAction SilentlyContinue)"
$title = if ($dumps) { 'CRASHED' } elseif (Test-Path C:\nm\state2.txt) { 'LOST THE NETWORK' } else { 'RESTARTED' }
for ($i = 0; $i -lt 60 -and -not (Say $title $text); $i++) { Start-Sleep 5 }
if ($dumps) {
  $cdb = Get-Item 'C:\Program Files (x86)\Windows Kits\10\Debuggers\*\cdb.exe' | Where-Object { $_.Directory.Name -eq $(if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }) } | Select-Object -First 1
  $a = if ($cdb) { & $cdb.FullName -z $dumps[0].FullName -y 'srv*C:\nm\sym*https://msdl.microsoft.com/download/symbols' -c '!analyze -v; kv 60; lm nt; lmvm wireguard; lmvm wintun; lmvm tcpip; q' 2>&1 | Out-String -Width 220 } else { 'no cdb here' }
  $null = Say "$title, analysed" ("$a`n--- before`n" + $text.Substring(0, [Math]::Min(9000, $text.Length)))
}
