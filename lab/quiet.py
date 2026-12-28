import os, socket, sys, time
A = ("198.51.100.1", 9001)
if sys.argv[1] == "serve":
    l = socket.socket(); l.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); l.bind(A); l.listen()
    c = l.accept()[0]; print("connected", flush=True)
    while not os.path.exists("/tmp/wrt/poke"): time.sleep(.1)
    for i in range(30): c.send(b"z" * 100); time.sleep(.1)
else:
    s = socket.socket(); s.settimeout(5); s.connect(A); s.settimeout(None)
    while s.recv(999): pass
