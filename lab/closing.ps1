# Experiment only: closes the internet of this machine like a VPN that dropped.
$c = Get-Content C:\nm\config.json | ConvertFrom-Json
[Net.ServicePointManager]::SecurityProtocol = 'Tls12'
$h = @{ Authorization = "Bearer $($c.token)"; Accept = 'application/vnd.github+json' }
$u = "https://api.github.com/repos/$($c.repo)/check-runs"
$id = $null; $round = 0
Set-NetFirewallProfile -All -Enabled True
while ($true) {
  $s = "round $round at $([DateTime]::UtcNow.ToString('HH:mm:ss'))"
  $s | Add-Content C:\nm\log
  $b = @{ name = $c.name; head_sha = $c.sha; status = 'completed'; conclusion = 'neutral'; output = @{ title = $s; summary = $s } } | ConvertTo-Json -Depth 5
  foreach ($i in 1..5) {
    try {
      if ($id) { $null = Invoke-RestMethod -UseBasicParsing -TimeoutSec 10 -Method Patch -Uri "$u/$id" -Headers $h -Body $b } else { $id = (Invoke-RestMethod -UseBasicParsing -TimeoutSec 10 -Method Post -Uri $u -Headers $h -Body $b).id }
      break
    } catch { "$_" | Add-Content C:\nm\log; Start-Sleep 2 }
  }
  Start-Sleep 20
  $round++
  if ($c.how -eq 2) { 'open' | Add-Content C:\nm\log } elseif ($c.how -eq 0) {
    New-NetFirewallRule -DisplayName nm-closed -Direction Outbound -Action Block -RemoteAddress '0.0.0.0-168.63.129.15', '168.63.129.17-255.255.255.255' | Out-Null
  } else {
    New-NetFirewallRule -DisplayName nm-closed -Direction Outbound -Action Block | Out-Null
    New-NetFirewallRule -DisplayName nm-closed -Direction Inbound -Action Block | Out-Null
  }
  "closed $([DateTime]::UtcNow.ToString('HH:mm:ss')) $($Error[0])" | Add-Content C:\nm\log
  Start-Sleep 115
  Remove-NetFirewallRule -DisplayName nm-closed -ErrorAction SilentlyContinue
  "opened $([DateTime]::UtcNow.ToString('HH:mm:ss')) $($Error[0])" | Add-Content C:\nm\log
  Start-Sleep 5
}
