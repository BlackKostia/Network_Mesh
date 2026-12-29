import http.server, os, subprocess, threading
one = threading.Lock()
def qmp(*a): subprocess.run(["sudo", "python3", "lab/qmp.py", *a], timeout=40)
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        b = self.rfile.read(int(self.headers["Content-Length"]))
        text = b.decode("utf-8", "replace").split(" ", 1)[1].strip()
        with one:
            if self.path == "/key": qmp("key", *text.split())
            if self.path == "/picture": qmp("picture", text + ".ppm")
        name = "done.txt" if self.path == "/done" else "log.txt"
        with open(os.path.join("shared", name), "ab") as f: f.write(b)
        self.send_response(200); self.end_headers()
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(("", 9999), H).serve_forever()
