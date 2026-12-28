. C:\OEM\say.ps1
if (-not (Test-Path C:\nm\trace.log)) { exit }
Start-Process 'C:\Program Files\Network_Mesh\network-mesh.exe' @('helper', 'lock', 'set')
foreach ($i in 1..3) {
  Get-Service 'WireGuardTunnel$nm-*', 'NetworkMeshWireGuard$nm-*' -ErrorAction SilentlyContinue | ForEach-Object { sc.exe config $_.Name start= disabled | Out-Null; Stop-Service -Force -NoWait $_.Name }
  Start-Sleep 5
}
Start-Sleep 20
$ev = Get-WinEvent -FilterHashtable @{ LogName = 'System'; Id = 41, 1001, 6008, 1074, 161 } -MaxEvents 9 -ErrorAction SilentlyContinue | ForEach-Object { "$($_.TimeCreated.ToString('HH:mm:ss')) $($_.Id) $(($_.Message -split "`n")[0])" }
Say "WINDOWS STARTED AGAIN`n$((Get-Content C:\nm\trace.log -Tail 30) -join "`n")`n$($ev -join "`n")"
foreach ($d in Get-Item C:\Windows\Minidump\*.dmp -ErrorAction SilentlyContinue) {
  curl.exe -s -f -m 60 --noproxy '*' --data-binary "@$($d.FullName)" http://172.17.0.1:9999/dump
}
Say 'crashed' done
