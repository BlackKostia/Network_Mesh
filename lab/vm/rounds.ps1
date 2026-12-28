. C:\OEM\t.ps1
$env:NM_REAL_EXE = 'C:\Program Files\Network_Mesh\network-mesh.exe'; $env:NM_GUARD = '1'
Set-Location C:\OEM
Note 'start'
T .\steer.test.exe '-test.run=^(TestPaths|TestGuard)$' '-test.v' '-test.timeout=2m'
T .\real.test.exe '-test.run=^TestRealSteer$' '-test.v' '-test.timeout=12m'
foreach ($i in 1..60) {
  Note "round $i"
  if ($i % 3 -eq 1) { T .\real.test.exe '-test.run=^TestRealLock$' '-test.v' '-test.timeout=9m'; Start-Sleep 10 }
  T .\real.test.exe '-test.run=^TestRealHome$' '-test.v' '-test.timeout=9m'
  Start-Sleep 10
}
