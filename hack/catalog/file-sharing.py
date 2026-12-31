# The text is in the bucket. The table knows which link opens it, how often it
# was opened, and when the link ends.
import secrets
def act(form):
    token = secrets.token_urlsafe(12)
    put(token, form["text"].encode())
    save("share", token, name=form["name"], opened=0, expires=int(time.time()) + int(form["minutes"]) * 60)
def api(method, path, headers, body):
    if method != "GET" or not path.startswith("/s/"): return None
    share = load("share", path[3:])
    if not share: return 410, {"error": "this link has ended"}, {}
    add("share", share["sk"], "opened")
    return 200, get(share["sk"]), {"Content-Type": "text/plain; charset=utf-8", "X-Content-Type-Options": "nosniff"}
def render(path):
    now = time.time()
    return page("File sharing", "Share a text by a link that stops working by itself.",
        "<form method=post><input name=name aria-label=Name value=notes.txt required> <select name=minutes aria-label=Lifetime><option value=1>1 minute<option value=60 selected>1 hour<option value=1440>1 day</select>"
        "<textarea name=text rows=3 aria-label=Text required>Only for you</textarea> <button>Make a link</button></form>",
        rows(["Link", "Opened", "Ends in"], [[f"<a href='/s/{s['sk']}'>{escape(s['name'])}</a>", s["opened"], f"{int((s['expires'] - now) / 60)} min"] for s in find("share", 50)]), AGAIN)
serve(render, act, api)
