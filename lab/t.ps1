# Runs a test and writes each line to the disk at once, for the time after a crash.
function Note($s) {
  $b = [Text.Encoding]::UTF8.GetBytes("$([DateTime]::UtcNow.ToString('HH:mm:ss')) $s`r`n")
  foreach ($i in 1..5) {
    try {
      $f = New-Object IO.FileStream 'C:\nm\trace.log', 'Append', 'Write', 'ReadWrite', 4096, 'WriteThrough'
      $f.Write($b, 0, $b.Length); $f.Flush($true); $f.Dispose(); return
    } catch { Start-Sleep -Milliseconds 50 }
  }
}
function T {
  $exe, $rest = $args
  Note "> $exe $rest"
  $script:dump = $false
  & $exe @rest 2>&1 | ForEach-Object {
    "$_"
    if ("$_" -match '^(panic|fatal|Exception)') { $script:dump = $true }
    # Of all goroutines only what is ours.
    if (-not $script:dump -or "$_" -match '^(panic|fatal|Exception)|running tests|Test|network-mesh|/internal/(engine|vpn|home|netsetup)/') { Note "$_" }
  }
  Note "< $LASTEXITCODE"
}
