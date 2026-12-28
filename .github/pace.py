# pace.py serve | pace.py get <host> <Mbit/s> <seconds>: a sender that sleeps in between
import socket, sys, time
if sys.argv[1] == "serve":
    s = socket.create_server(("", 5300))
    while True:
        c, _ = s.accept()
        try:
            rate = int(c.recv(20)); part = b"\0" * (rate * 1000000 // 8 // 200); begun = time.monotonic(); n = 0
            while True:
                c.sendall(part); n += 1
                time.sleep(max(0, begun + n / 200 - time.monotonic()))
        except OSError: pass
c = socket.create_connection((sys.argv[2], 5300)); c.sendall(sys.argv[3].encode())
got, buf = 0, bytearray(1 << 20)
def cpu():
    f = open("/proc/stat").readline().split(); return sum(map(int, f[1:4])) + sum(map(int, f[6:9]))
time.sleep(1); c.recv_into(buf); a, t = cpu(), time.monotonic()
while time.monotonic() - t < float(sys.argv[4]): got += c.recv_into(buf)
d = time.monotonic() - t
print("%.0f Mbit/s, processor %.1f%% of one core" % (got * 8 / d / 1e6, (cpu() - a) / d))
