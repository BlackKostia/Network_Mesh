$out = '\\host.lan\Data'
function Say($t) { "$(Get-Date -Format s) $t" | Out-File -Append -Encoding utf8 "$out\log.txt" }
foreach ($i in 1..30) { if (Test-Path $out) { break }; Start-Sleep 2 }
if (Test-Path "$out\done.txt") { exit }
Say "test: $((whoami /groups | Select-String 'S-1-16-|S-1-5-32-544') -join ' | ')"
Say "EnableLUA $((Get-ItemProperty HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System).EnableLUA)"
$dir = 'C:\Program Files\Network_Mesh'
$env:NM_REAL_EXE = "$dir\network-mesh.exe"
$env:NM_SETUP = (Get-Item C:\OEM\network-mesh-setup-*.exe).FullName
$env:NM_PROOF = Get-Content C:\OEM\proof.txt
New-Item -Force -ItemType Directory C:\Users\Public\nm | Out-Null
$ok = $true
function Run($name, $file, $test, $cred) {
  $a = @{ FilePath = $file; ArgumentList = "-test.run=^$test`$ -test.v -test.timeout=20m"; PassThru = $true; RedirectStandardOutput = "C:\Users\Public\nm\$name.txt"; RedirectStandardError = "C:\Users\Public\nm\$name.err"; WorkingDirectory = 'C:\Users\Public\nm' }
  if ($cred) { $a.Credential = $cred }
  $p = Start-Process @a; $null = $p.Handle; $p.WaitForExit()
  Say "--- $name, exit code $($p.ExitCode)`n$((Get-Content -Encoding utf8 "C:\Users\Public\nm\$name.txt", "C:\Users\Public\nm\$name.err") -join "`n")"
  if ($p.ExitCode -ne 0) { $script:ok = $false }
}
$env:NM_QUIET = 'refuse'
Copy-Item "$dir\real.test.exe" C:\Users\Public\nm\outside.exe
Run 'from another folder' C:\Users\Public\nm\outside.exe TestRealNotQuiet
$cred = New-Object PSCredential 'plain', (ConvertTo-SecureString 'Plain-User1' -AsPlainText -Force)
Run 'another user without rights' "$dir\real.test.exe" TestRealNotQuiet $cred
$env:NM_QUIET = 'admin'
Run 'the administrator' "$dir\real.test.exe" TestRealQuiet
Say ((Get-CimInstance Win32_Process | Where-Object Name -match 'network-mesh|consent' | ForEach-Object { "$($_.Name) $($_.SessionId) $($_.CommandLine)" }) -join "`n")
Say (whoami /groups | Select-String Label)
if ($ok) { 'ok' } else { 'failed' } | Set-Content "$out\done.txt"
