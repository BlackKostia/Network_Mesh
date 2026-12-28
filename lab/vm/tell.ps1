# Sends the new lines of the trace outside whenever the network is open.
. C:\OEM\say.ps1
$n = 0
while ($true) {
  Start-Sleep 10
  $l = @(Get-Content C:\nm\trace.log -ErrorAction SilentlyContinue)
  if ($l.Count -le $n) { continue }
  $f = 'C:\nm\tell.txt'
  $text = $l[$n..($l.Count - 1)] | Where-Object { $_ -match 'round|^.{9}[<>] |--- |_test.go|FAIL|panic' } | ForEach-Object { $_.Substring(0, [Math]::Min(160, $_.Length)) }
  [IO.File]::WriteAllText($f, (($text -join "`n") + "`n"))
  curl.exe -s -f -m 5 --noproxy '*' --data-binary "@$f" http://172.17.0.1:9999/log
  if ($LASTEXITCODE -eq 0) { $n = $l.Count }
}
