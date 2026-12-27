$ErrorActionPreference = 'Continue'
$lab = "$env:RUNNER_TEMP\lab"; mkdir $lab -Force | Out-Null
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$msi = "$lab\o.msi"
curl.exe -sSfL -o $msi "https://swupdate.openvpn.org/community/releases/OpenVPN-2.7.10-I001-$arch.msi"
"== MSI"; (Get-Item $msi).Length; (Get-FileHash $msi).Hash; (Get-AuthenticodeSignature $msi).SignerCertificate.Subject
Start-Process msiexec -ArgumentList "/a `"$msi`" /qn TARGETDIR=`"$lab\x`" /l*v `"$lab\a.log`"" -Wait
"== extracted"; Get-ChildItem $lab\x -Recurse -File | ForEach-Object { '{0,10} {1}' -f $_.Length, $_.FullName.Substring("$lab\x".Length) }
$exe = (Get-ChildItem $lab\x -Recurse -Filter openvpn.exe | Select-Object -First 1)
if (-not $exe) { Get-Content $lab\a.log -Tail 40; exit 1 }
$dst = 'C:\Program Files\Network_Mesh\OpenVPN'
mkdir "$dst\bin","$dst\config","$dst\log" -Force | Out-Null
foreach ($n in 'openvpn.exe','openvpnserv.exe','tapctl.exe','*.dll') { Get-ChildItem $exe.Directory -Filter $n | Copy-Item -Destination "$dst\bin" }
"== used"; Get-ChildItem $dst\bin | Format-Table Name,Length; Get-ChildItem $dst\bin | ForEach-Object { (Get-AuthenticodeSignature $_.FullName).Status.ToString() + ' ' + $_.Name }
"== drivers"
curl.exe -sSfL -o $lab\dco.zip "https://github.com/OpenVPN/ovpn-dco-win/releases/download/2.8.15/ovpn-dco-win-2.8.15-$arch.zip"
curl.exe -sSfL -o $lab\tap.zip https://github.com/OpenVPN/tap-windows6/releases/download/9.27.0/dist.win10.zip
Expand-Archive $lab\dco.zip $lab\dco; Expand-Archive $lab\tap.zip $lab\tap
Get-ChildItem $lab\dco,$lab\tap -Recurse -File | ForEach-Object { '{0,9} {1}' -f $_.Length, $_.FullName.Substring($lab.Length) }
Get-ChildItem $lab\dco -Recurse -Filter *.inf | Where-Object { $_.FullName -notmatch 'win7' } | ForEach-Object { pnputil /add-driver $_.FullName }
Get-ChildItem $lab\tap -Recurse -Filter *.inf | Where-Object { $_.FullName -match $arch } | ForEach-Object { pnputil /add-driver $_.FullName }
'adapters before: ' + @(Get-NetAdapter -IncludeHidden | Where-Object InterfaceDescription -match 'openvpn|tap-').Count
$inst = '$NetworkMesh'
$k = "HKLM:\SOFTWARE\OpenVPN$inst"; New-Item $k -Force | Out-Null; Set-Item $k $dst
Set-ItemProperty $k exe_path "$dst\bin\openvpn.exe"; Set-ItemProperty $k config_dir "$dst\config"; Set-ItemProperty $k log_dir "$dst\log"
New-Service -Name NetworkMeshOpenVPN -BinaryPathName "`"$dst\bin\openvpnserv.exe`" -instance interactive `"$inst`"" | Out-Null
Start-Service NetworkMeshOpenVPN; Get-Service NetworkMeshOpenVPN, OpenVPN* | Format-Table Name,Status
Get-ChildItem \\.\pipe\ | Where-Object Name -match openvpn | ForEach-Object Name
"== server"
$env:OVLAB = $lab; $env:LAB_IP = (Get-NetIPConfiguration | Where-Object IPv4DefaultGateway | Select-Object -First 1).IPv4Address.IPAddress
$srv = Start-Process .\pocket.test.exe -ArgumentList '-test.run=^TestWinLab$','-test.v','-test.timeout=20m' -PassThru -RedirectStandardOutput $lab\srv.txt -RedirectStandardError $lab\srv.err
foreach ($i in 1..30) { if (Test-Path $lab\lab.ovpn) { break }; Start-Sleep 1 }
function Talk($ip, $port, $say) {
  try { $c = [Net.Sockets.TcpClient]::new(); if (-not $c.ConnectAsync($ip, $port).Wait(5000)) { return 'no connection' }
    $s = $c.GetStream(); $s.ReadTimeout = 5000; $b = [Text.Encoding]::ASCII.GetBytes("$say`n"); $s.Write($b, 0, $b.Length)
    $r = [IO.StreamReader]::new($s).ReadLine(); $c.Close(); $r } catch { "$_" }
}
function Try-Case($name, $extra) {
  "`n==== $name"
  $cfg = (Get-Content $lab\lab.ovpn -Raw) -replace 'client', "client`n$extra"
  [IO.File]::WriteAllText("$dst\config\$name.ovpn", $cfg)
  $port = Get-Random -Minimum 20000 -Maximum 40000
  $p = [IO.Pipes.NamedPipeClientStream]::new('.', "openvpn$inst\service", 'InOut', 'None', 'Impersonation')
  $p.Connect(5000); $p.ReadMode = 'Message'
  $m = "$dst\config`0--config `"$name.ovpn`" --log `"$dst\log\$name.log`" --management 127.0.0.1 $port stdin --management-query-passwords --management-hold --auth-retry interact`0managepw`n`0"
  $b = [Text.Encoding]::Unicode.GetBytes($m); $p.Write($b, 0, $b.Length); $p.Flush()
  $r = [byte[]]::new(2048); $n = $p.Read($r, 0, 2048); 'service says: ' + ([Text.Encoding]::Unicode.GetString($r, 0, $n) -replace "`n", ' | ')
  $c = $null; foreach ($i in 1..20) { try { $c = [Net.Sockets.TcpClient]::new('127.0.0.1', $port); break } catch { Start-Sleep -Milliseconds 300 } }
  $s = $c.GetStream(); $s.ReadTimeout = 20000; $rd = [IO.StreamReader]::new($s); $wr = [IO.StreamWriter]::new($s); $wr.AutoFlush = $true
  $wr.WriteLine('managepw')
  $sw = [Diagnostics.Stopwatch]::StartNew()
  try { while ($sw.Elapsed.TotalSeconds -lt 30) {
    $l = $rd.ReadLine(); if ($l -match '^>(PASSWORD|STATE|FATAL|HOLD)') { "  mgmt $l" }
    if ($l -match '^>HOLD') { $wr.WriteLine('state on') }
    if ($l -match '^SUCCESS: real-time state') { $wr.WriteLine('hold release') }
    if ($l -match "^>PASSWORD:Need 'Auth'") { $wr.WriteLine('username "Auth" "kostia"') }
    if ($l -match "^SUCCESS: 'Auth' username") { $wr.WriteLine('password "Auth" "secret word"') }
    if ($l -match ',CONNECTED,|^>FATAL') { break } } } catch { "$_" }
  'connected after {0:n1} s' -f $sw.Elapsed.TotalSeconds
  Start-Sleep 2
  Get-NetAdapter | Where-Object InterfaceDescription -match 'openvpn|tap' | Format-Table Name,InterfaceDescription,Status | Out-String
  Get-NetRoute -DestinationPrefix 10.50.0.0/24 -ErrorAction SilentlyContinue | Format-Table DestinationPrefix,NextHop,InterfaceAlias | Out-String
  'inside 10.50.0.5: ' + (Talk 10.50.0.5 80 hello)
  'gateway: ' + (Talk 10.8.0.1 80 hello)
  Get-DnsClientNrptRule | Format-Table Namespace,NameServers | Out-String
  Get-DnsClientServerAddress -AddressFamily IPv4 | Where-Object ServerAddresses | Format-Table InterfaceAlias,ServerAddresses | Out-String
  'name: ' + ((Resolve-DnsName x.plant.example -Type A -DnsOnly -ErrorAction SilentlyContinue | ForEach-Object IPAddress) -join ',')
  'runs as: ' + ((Get-CimInstance Win32_Process -Filter "Name='openvpn.exe'" | ForEach-Object { (Invoke-CimMethod -InputObject $_ -MethodName GetOwner).User }) -join ',')
  $wr.WriteLine('signal SIGTERM'); Start-Sleep 4; $c.Close(); $p.Close()
  'left after the end: ' + @(Get-Process openvpn -ErrorAction SilentlyContinue).Count + ' processes, routes ' + @(Get-NetRoute -DestinationPrefix 10.50.0.0/24 -ErrorAction SilentlyContinue).Count
  "-- offload"; Get-Content "$dst\log\$name.log" | Select-String 'offload|dco|options error|warning|note' | ForEach-Object Line
  Get-Content "$dst\log\$name.log" | Where-Object { $_ -notmatch 'MANAGEMENT|^$' } | Select-Object -Last 8
}
Try-Case 'modern' ''
Try-Case 'dco-forced' "windows-driver ovpn-dco`ndata-ciphers AES-256-GCM"
Try-Case 'tap-fallback' 'disable-dco'
"`n== remove"; Stop-Service NetworkMeshOpenVPN; Get-Service NetworkMeshOpenVPN | Format-Table Name,Status
Get-ItemProperty HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\* | Where-Object DisplayName -match 'OpenVPN' | Format-List DisplayName
New-Item $lab\done -Force | Out-Null; Start-Sleep 2; Get-Content $lab\srv.txt,$lab\srv.err -Tail 10
exit 0
