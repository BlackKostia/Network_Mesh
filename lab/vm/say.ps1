# Tells the computer outside, which writes it down.
function Say($t, $to = 'log') {
  $f = [IO.Path]::GetTempFileName()
  [IO.File]::WriteAllText($f, "$(Get-Date -Format s) $t`n")
  foreach ($i in 1..60) { curl.exe -s -f -m 10 --noproxy '*' --data-binary "@$f" "http://172.17.0.1:9999/$to"; if ($LASTEXITCODE -eq 0) { break }; Start-Sleep 2 }
  Remove-Item $f
}
