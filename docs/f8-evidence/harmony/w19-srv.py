import http.server, socketserver, time, os, sys

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 8897
ROOT = r"C:\Users\ZhenAn\AppData\Local\Temp\xdw19srv"
os.makedirs(ROOT, exist_ok=True)
p = os.path.join(ROOT, "small.bin")
if not os.path.exists(p) or os.path.getsize(p) != 2 * 1024 * 1024:
    with open(p, "wb") as f:
        f.write(os.urandom(2 * 1024 * 1024))

class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, fmt, *a):
        sys.stderr.write("%s %s\n" % (self.address_string(), fmt % a))
    def do_HEAD(self):
        sz = os.path.getsize(p)
        self.send_response(200)
        self.send_header("Content-Type", "application/octet-stream")
        self.send_header("Content-Length", str(sz))
        self.send_header("Accept-Ranges", "none")
        self.end_headers()
    def do_GET(self):
        if not self.path.startswith("/small.bin"):
            self.send_error(404)
            return
        sz = os.path.getsize(p)
        self.send_response(200)
        self.send_header("Content-Type", "application/octet-stream")
        self.send_header("Content-Length", str(sz))
        self.end_headers()
        with open(p, "rb") as f:
            while True:
                b = f.read(64 * 1024)
                if not b:
                    break
                self.wfile.write(b)
                self.wfile.flush()
                time.sleep(0.06)

class S(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

S(("127.0.0.1", PORT), H).serve_forever()
