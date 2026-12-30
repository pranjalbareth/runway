import html, http.server, urllib.parse
STYLE = """<style>body{background:#0b0d0a;color:#e8eee0;font:16px/1.5 system-ui;max-width:44rem;margin:3rem auto;padding:0 1rem}
h1{font-size:2.4rem;color:#c6ff3d}input,button{font:inherit;padding:.5rem .8rem;border-radius:.4rem;border:1px solid #55604a;background:#161a13;color:inherit}
button{background:#c6ff3d;color:#0b0d0a}a{color:#c6ff3d}code{color:#aebf9a}</style>"""
def serve(render, act):
    class Page(http.server.BaseHTTPRequestHandler):
        def reply(self, status, body, **headers):
            self.send_response(status)
            for k, v in {"Content-Type": "text/html; charset=utf-8", "Content-Length": str(len(body)), **headers}.items():
                self.send_header(k.replace("_", "-"), v)
            self.end_headers()
            self.wfile.write(body)
        def do_GET(self):
            try:
                self.reply(200, ("<!doctype html><meta name=viewport content='width=device-width'>" + STYLE + render(self.path)).encode())
            except Exception as e:
                self.reply(502, f"{STYLE}<h1>Not yet</h1><p>{html.escape(str(e))}".encode())
        def do_POST(self):
            form = urllib.parse.parse_qs(self.rfile.read(int(self.headers.get("Content-Length", 0))).decode())
            act({k: v[0] for k, v in form.items()})
            self.reply(303, b"", Location="/")
        def log_message(self, text, *args):
            print(text % args, flush=True)
    print("listening on 8080", flush=True)
    http.server.ThreadingHTTPServer(("", 8080), Page).serve_forever()
