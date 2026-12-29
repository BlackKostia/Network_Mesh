# qmp.py picture FILE.ppm | qmp.py key NAME: a picture of the screen, or a key press.
import json, socket, sys, time
if sys.argv[1] == "picture": c = {"execute": "screendump", "arguments": {"filename": "/storage/" + sys.argv[2]}}
else: c = {"execute": "send-key", "arguments": {"keys": [{"type": "qcode", "data": k} for k in sys.argv[2:]]}}
s = socket.socket(socket.AF_UNIX); s.settimeout(20); s.connect("/mnt/vm/qmp.sock")
f = s.makefile("rw")
f.readline()
for x in ({"execute": "qmp_capabilities"}, c):
    f.write(json.dumps(x) + "\n"); f.flush()
    while True:
        r = json.loads(f.readline())
        if "return" in r or "error" in r: break
print(sys.argv[1:], r, flush=True)
