# As the system, from each start on: what goes on, and a no to each question.
. C:\OEM\say.ps1
Say "started; $((quser 2>&1) -join ' | ')"
$n = 0
while ($true) {
  foreach ($p in Get-Process consent -ErrorAction SilentlyContinue) { if (((Get-Date) - $p.StartTime).TotalSeconds -gt 6) { $p | Stop-Process -Force } }
  Start-Sleep 1
  if (++$n % 60 -eq 0) { Say "watch: $((quser 2>&1) -join ' | '); task $((Get-ScheduledTask nm-test).State) $((Get-ScheduledTaskInfo nm-test).LastTaskResult); $((Get-Process real.test, outside, network-mesh, consent -ErrorAction SilentlyContinue).Name -join ' ')" }
}
