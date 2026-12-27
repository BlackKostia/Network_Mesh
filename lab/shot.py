import json, socket
s = socket.socket(socket.AF_UNIX); s.settimeout(20); s.connect("/mnt/vm/qmp.sock")
f = s.makefile("rw")
f.readline()
for c in ({"execute": "qmp_capabilities"}, {"execute": "screendump", "arguments": {"filename": "/storage/s.ppm"}}):
    f.write(json.dumps(c) + "\n"); f.flush()
    while True:
        r = json.loads(f.readline())
        if "return" in r or "error" in r: break
print(r)
