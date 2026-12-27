# As the system, from each start on: what goes on, and a no to each question.
. C:\OEM\say.ps1
Say "started; $((quser 2>&1) -join ' | ')"
$n = 0
while ($true) {
  # Ending consent.exe instead makes Windows show a message that waits for a click.
  foreach ($p in Get-Process consent -ErrorAction SilentlyContinue) { if (((Get-Date) - $p.StartTime).TotalSeconds -gt 5) { Say "question $($p.Id)" ask; Start-Sleep 3 } }
  Start-Sleep 1
  if (++$n % 60 -eq 0) { Say "watch: $((quser 2>&1) -join ' | '); task $((Get-ScheduledTask nm-test).State) $((Get-ScheduledTaskInfo nm-test).LastTaskResult); $((Get-Process real.test, outside, network-mesh, consent -ErrorAction SilentlyContinue).Name -join ' ')" }
}
