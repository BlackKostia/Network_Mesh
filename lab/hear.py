import http.server, os
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        b = self.rfile.read(int(self.headers["Content-Length"]))
        name = "done.txt" if self.path == "/done" else "log.txt"
        with open(os.path.join("shared", name), "ab") as f: f.write(b)
        self.send_response(200); self.end_headers()
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(("", 9999), H).serve_forever()
