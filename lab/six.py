# Every kind of packet with IPv6 from the television.
import socket, subprocess, time
A = "2001:db8:ffff::"
slow = ""
for port in (80, 443, 53, 853):
    t = time.time(); s = socket.socket(socket.AF_INET6); s.settimeout(3)
    try: s.connect((A + "1", port))
    except OSError: pass
    if time.time() - t > .5: slow = " slow"
for a in ("1", "2"):
    for port in (53, 443, 9000, 51820):
        u = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM); u.settimeout(.2)
        try:
            for i in range(3): u.sendto(b"x" * (1300 if i == 2 else 40), (A + a, port))
            u.recv(99)
        except OSError: pass
    subprocess.run(["ping", "-6", "-c1", "-W1", A + a], capture_output=True)
# names from the router itself
for r in ("2001:db8:2::1",):
    u = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM); u.settimeout(1)
    try:
        u.sendto(b"\0\1\1\0\0\1\0\0\0\0\0\0\7openwrt\3org\0\0\1\0\1", (r, 53)); u.recv(999); slow += " names"
    except OSError: pass
print(slow, end="")
