# qmp.py picture FILE.ppm | qmp.py key NAME: a picture of the screen, or a key press.
import json, socket, sys, time
if sys.argv[1] == "picture": c = {"execute": "screendump", "arguments": {"filename": "/storage/" + sys.argv[2]}}
elif sys.argv[1] == "reset": c = {"execute": "system_reset"}
elif sys.argv[1] == "cpus": c = {"execute": "human-monitor-command", "arguments": {"command-line": "info registers -a"}}
else: c = {"execute": "send-key", "arguments": {"keys": [{"type": "qcode", "data": k} for k in sys.argv[2:]]}}
s = socket.socket(socket.AF_UNIX); s.settimeout(20); s.connect("/mnt/vm/qmp.sock")
f = s.makefile("rw")
f.readline()
for x in ({"execute": "qmp_capabilities"}, c):
    f.write(json.dumps(x) + "\n"); f.flush()
    while True:
        r = json.loads(f.readline())
        if "return" in r or "error" in r: break
if sys.argv[1] == "cpus": r = [l for l in r["return"].splitlines() if l.startswith(("CPU#", "RIP"))]
print(sys.argv[1:], r, flush=True)
