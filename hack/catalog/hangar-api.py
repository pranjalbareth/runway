# Counts visits in Redis, speaking its simple protocol directly.
import http.server, json, os, signal, socket, sys
signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
class Api(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        try:
            with socket.create_connection((os.environ["CACHE_HOST"], 6379), 3) as s:
                s.sendall(b"INCR visits\r\n")
                count, status = int(s.recv(64)[1:]), 200
        except (OSError, ValueError):
            count, status = None, 503
        body = json.dumps({"visits": count, "answered_by": socket.gethostname()}).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
http.server.ThreadingHTTPServer(("", 8080), Api).serve_forever()
