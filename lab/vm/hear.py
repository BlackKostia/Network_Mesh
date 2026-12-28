import http.server, os, subprocess, threading
one = threading.Lock()
asked = 0
def qmp(*a): subprocess.run(["sudo", "python3", "lab/vm/qmp.py", *a], timeout=40)
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        global asked
        b = self.rfile.read(int(self.headers["Content-Length"]))
        if self.path == "/ask": # a question of Windows is open: No, with the keyboard
            with one:
                asked += 1
                if asked <= 4: qmp("picture", f"question-{asked}.ppm")
                qmp("key", "esc")
        name = {"/done": "done.txt", "/dump": "mini.dmp"}.get(self.path, "log.txt")
        with open(os.path.join("shared", name), "ab") as f: f.write(b)
        self.send_response(200); self.end_headers()
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(("", 9999), H).serve_forever()
