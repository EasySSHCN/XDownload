"""Throttled Range-capable static server for XDownload e2 card test.
Serves big2.bin on 127.0.0.1:8898 at ~RATE bytes/s so the engine keeps a
steady non-zero downloadSpeed for the whole 8s window."""
import os, sys, time, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = r"C:\Users\ZhenAn\AppData\Local\Temp\xdseed6"
RATE = 400 * 1024               # 400 KiB/s per connection; engine opens N segments,
                                # so total ~= N x RATE -> keeps 1 GiB running ~10 min
CHUNK = 16 * 1024


class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *a):
        sys.stderr.write("[seed] " + (fmt % a) + "\n")
        sys.stderr.flush()

    def _target(self):
        p = self.path.split("?")[0].lstrip("/")
        full = os.path.join(ROOT, p)
        return full if os.path.isfile(full) else None

    def do_HEAD(self):
        f = self._target()
        if not f:
            self.send_response(404); self.send_header("Content-Length", "0"); self.end_headers(); return
        n = os.path.getsize(f)
        self.send_response(200)
        self.send_header("Content-Length", str(n))
        self.send_header("Accept-Ranges", "bytes")
        self.send_header("Content-Type", "application/octet-stream")
        self.end_headers()

    def do_GET(self):
        f = self._target()
        if not f:
            self.send_response(404); self.send_header("Content-Length", "0"); self.end_headers(); return
        n = os.path.getsize(f)
        start, end = 0, n - 1
        rng = self.headers.get("Range")
        if rng and rng.startswith("bytes="):
            s = rng[6:].split(",")[0].strip()
            a, _, b = s.partition("-")
            if a:
                start = int(a)
                if b:
                    end = min(int(b), n - 1)
            elif b:
                start = max(n - int(b), 0)
            self.send_response(206)
            self.send_header("Content-Range", "bytes %d-%d/%d" % (start, end, n))
        else:
            self.send_response(200)
        length = end - start + 1
        self.send_header("Content-Length", str(length))
        self.send_header("Accept-Ranges", "bytes")
        self.send_header("Content-Type", "application/octet-stream")
        self.end_headers()

        budget = float(RATE)
        t0 = time.time()
        sent = 0
        with open(f, "rb") as fh:
            fh.seek(start)
            while sent < length:
                n2 = min(CHUNK, length - sent)
                buf = fh.read(n2)
                if not buf:
                    break
                try:
                    self.wfile.write(buf)
                except (BrokenPipeError, ConnectionResetError):
                    return
                sent += len(buf)
                budget -= len(buf)
                if budget <= 0:
                    target = t0 + sent / RATE
                    d = target - time.time()
                    if d > 0:
                        time.sleep(d)


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", 8898), H).serve_forever()
