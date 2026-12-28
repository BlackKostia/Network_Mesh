# Says who asks, over HTTP on both kinds of addresses, and notes who asks for names.
import http.server, socket, threading
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        b = s.client_address[0].encode()
        s.send_response(200); s.send_header("Content-Length", str(len(b))); s.end_headers(); s.wfile.write(b)
    def log_message(s, *a): pass
class S6(http.server.ThreadingHTTPServer): address_family = socket.AF_INET6
threading.Thread(target=http.server.ThreadingHTTPServer(("198.51.100.1", 8080), H).serve_forever, daemon=True).start()
threading.Thread(target=S6(("2001:db8:ffff::1", 8080), H).serve_forever, daemon=True).start()
u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.bind(("10.2.0.1", 53))
while True:
    d, a = u.recvfrom(500)
    with open("/tmp/wrt/dns.log", "a") as f: f.write(a[0] + "\n")
    u.sendto(d[:2] + b"\x81\x83" + d[4:], a)
