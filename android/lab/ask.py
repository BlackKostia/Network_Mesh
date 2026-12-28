import glob, os, re, subprocess, sys, time
os.makedirs('out', exist_ok=True)
def adb(*a, t=60):
    try: return subprocess.run(['adb', *a], capture_output=True, text=True, timeout=t, errors='replace').stdout.strip()
    except subprocess.TimeoutExpired: return ''
sh = lambda c, t=60: adb('shell', c, t=t)
subprocess.run(['adb', 'wait-for-device'], timeout=300)
while sh('getprop sys.boot_completed') != '1': time.sleep(2)
for k in ('package_verifier_enable', 'verifier_verify_adb_installs', 'package_verifier_user_consent'): sh(f'settings put global {k} 1')
sh('svc power stayon true; input keyevent 82'); time.sleep(60)
print(sh('settings list global | grep -i verif'), sh('dumpsys package com.android.vending | grep versionName'), sh('dumpsys package com.google.android.gms | grep versionName | head -1'), sep='\n')
def texts():
    sh('uiautomator dump /sdcard/u.xml')
    x = sh('cat /sdcard/u.xml')
    return [m for m in re.findall(r' text="([^"]+)"', x)], x
def one(apk, r):
    name = os.path.basename(apk)[:-4]
    for p in ('', '.lab'): adb('uninstall', 'io.github.blackkostia.networkmesh' + p)
    adb('logcat', '-c'); sh('input keyevent 3')
    p = subprocess.Popen(['adb', 'install', '-r', apk], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    said, start = [], time.time()
    while p.poll() is None and time.time() - start < 100:
        front = sh('dumpsys activity activities | grep ResumedActivity')
        if 'vending' in front or 'packageinstaller' in front:
            t, x = texts()
            if t and t not in said:
                said.append(t); n = f'out/{name}-{r}-{len(said)}'
                open(n + '.png', 'wb').write(subprocess.run(['adb', 'exec-out', 'screencap', '-p'], capture_output=True).stdout); open(n + '.xml', 'w').write(x)
                m = re.search(r'text="More details"[^>]*bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"', x)
                if m and len(said) == 1: a, b, c, d = map(int, m.groups()); sh(f'input tap {(a+c)//2} {(b+d)//2}'); time.sleep(2); continue
                if len(said) >= 3 or time.time() - start > 40: sh('input keyevent 4')
        time.sleep(1.5)
    if p.poll() is None: sh('input keyevent 4'); time.sleep(3); p.kill()
    log = adb('logcat', '-d'); open(f'out/{name}-{r}.log', 'w').write(log)
    print(f'=== round {r} {name}: {p.stdout.read().strip()[-160:]!r} after {time.time()-start:.0f}s\n   screen: {said}')
    for l in [l for l in log.split('\n') if re.search(r'verif', l, re.I) and re.search(r'Finsky|PackageManager|Verif', l)][:14]: print('   ', l[:260])
    sys.stdout.flush()
for r in (1, 2):
    for a in sorted(glob.glob(sys.argv[1] + '/*.apk')): one(a, r)
