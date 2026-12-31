import html, http.server, os, urllib.parse, uuid
from html import escape
STYLE = """<style>body{background:#0b0d0a;color:#e8eee0;font:16px/1.5 system-ui;max-width:52rem;margin:3rem auto;padding:0 1rem}
h1{font-size:2.4rem;color:#c6ff3d;margin-bottom:.4rem}input,button,textarea,select{font:inherit;padding:.5rem .8rem;border-radius:.4rem;border:1px solid #55604a;background:#161a13;color:inherit}
button{background:#c6ff3d;color:#0b0d0a;cursor:pointer}a{color:#c6ff3d}code,pre{color:#aebf9a;overflow-wrap:anywhere;white-space:pre-wrap}form{display:flex;flex-wrap:wrap;gap:.6rem;align-items:center;margin:1.2rem 0}
td form{margin:0}textarea{width:100%}table{border-collapse:collapse;width:100%}th,td{text-align:left;padding:.45rem .8rem .45rem 0;border-bottom:1px solid #2f3429;overflow-wrap:anywhere}th{color:#a3ab97;font-weight:500}</style>"""
def page(title, text, *parts): return f"<title>{title}</title><h1>{title}</h1><p>{text}</p>" + "".join(parts)
def rows(heads, items, none="Nothing yet"):
    if not items: return f"<p><code>{none}</code></p>"
    return "<table><tr>" + "".join(f"<th>{h}" for h in heads) + "</tr>" + "".join("<tr>" + "".join(f"<td>{c}" for c in i) + "</tr>" for i in items) + "</table>"
AGAIN = "<p><a href='/'>Look again</a></p>"
# render(path) makes a page, act(form) handles a form. api(method, path,
# headers, body) may answer first, with (status, body, headers) or None.
def serve(render, act=None, api=None):
    class Page(http.server.BaseHTTPRequestHandler):
        def reply(self, status, body=b"", headers=None):
            self.send_response(status)
            for k, v in {"Content-Type": "text/html; charset=utf-8", "Content-Length": str(len(body)), **(headers or {})}.items():
                self.send_header(k, v)
            self.end_headers()
            self.wfile.write(body)
        def answer(self):
            try:
                body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
                special = api and api(self.command, self.path, self.headers, body)
                if special:
                    status, out, more = special
                    self.reply(status, out if isinstance(out, bytes) else (json.dumps(out) + "\n").encode(), {"Content-Type": "application/json", **more})
                elif self.command == "GET":
                    self.reply(200, ("<!doctype html><html lang=en><meta charset=utf-8><meta name=viewport content='width=device-width'>" + STYLE + render(self.path)).encode())
                elif self.command == "POST" and act:
                    act({k: v[0] for k, v in urllib.parse.parse_qs(body.decode()).items()})
                    self.reply(303, headers={"Location": "/"})
                else:
                    self.reply(405, b"Not here")
            except Exception as e:
                print("failed:", repr(e), flush=True)
                self.reply(502, f"{STYLE}<h1>Not yet</h1><p>{escape(str(e))}".encode())
        do_GET = do_POST = do_PUT = do_DELETE = answer
        def log_message(self, text, *args):
            print(text % args, flush=True)
    print("listening on 8080", flush=True)
    http.server.ThreadingHTTPServer(("", int(os.environ.get("PORT", 8080))), Page).serve_forever()
