# Connections that stay open. "serve" is the internet, "keep" the device: both
# sides keep talking, whatever happens.
import socket, sys, threading, time
A4, A6, P = "198.51.100.1", "2001:db8:ffff::1", 9000
def talk(send):
    while True:
        try: send(b"x" * 100)
        except BlockingIOError: pass
        except OSError as e:
            if e.errno in (32, 104, 110): return
        time.sleep(.1)
def drain(s):
    try:
        while s.recv(4096): pass
    except OSError: pass
def run(*a): threading.Thread(target=lambda: a[0](*a[1:]), daemon=True).start()
def tcp(s): s.setblocking(True); run(drain, s); run(talk, s.send)
def listen(fam, a):
    l = socket.socket(fam); l.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); l.bind((a, P)); l.listen()
    while True: tcp(l.accept()[0])
if sys.argv[1] == "serve":
    run(listen, socket.AF_INET, A4); run(listen, socket.AF_INET6, A6)
    u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.bind((A4, P)); seen = {}
    def push():
        while True:
            for a, t in list(seen.items()):
                if time.time() - t < 60: u.sendto(b"y" * 100, a)
            time.sleep(.1)
    run(push)
    while True: _, a = u.recvfrom(999); seen[a] = time.time()
for fam, kind, a in ((socket.AF_INET, socket.SOCK_STREAM, A4), (socket.AF_INET, socket.SOCK_DGRAM, A4), (socket.AF_INET6, socket.SOCK_STREAM, A6)):
    try:
        s = socket.socket(fam, kind); s.settimeout(3); s.connect((a, P)); tcp(s)
    except OSError as e: print(fam, kind, e, flush=True)
time.sleep(600)
