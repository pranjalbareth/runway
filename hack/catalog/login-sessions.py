# The browser holds a random number. Who it belongs to is in the table, where
# it ends by itself. So any replica knows it, and signing out really works.
import http.cookies, secrets
MINUTES = int(os.environ["MINUTES"])
def who(headers):
    jar = http.cookies.SimpleCookie(headers.get("Cookie", ""))
    return "session" in jar and load("session", jar["session"].value)
def api(method, path, headers, body):
    session = who(headers)
    if method == "GET" and path == "/me":
        return (200, {"user": session["user"], "seconds_left": session["expires"] - int(time.time())}, {}) if session else (401, {"error": "not signed in"}, {})
    if method == "POST" and path == "/sign-out":
        if session: drop("session", session["sk"])
        return 303, b"", {"Location": "/", "Set-Cookie": "session=; Max-Age=0; Path=/"}
    if method == "POST" and path == "/sign-in":
        token, name = secrets.token_urlsafe(24), urllib.parse.parse_qs(body.decode())["name"][0]
        save("session", token, user=name, expires=int(time.time()) + MINUTES * 60)
        return 303, b"", {"Location": "/", "Set-Cookie": f"session={token}; Max-Age={MINUTES * 60}; Path=/; HttpOnly; SameSite=Lax"}
def render(path):
    now = time.time()
    return page("Login sessions", f"Sign in with any name. The session is one item in DynamoDB and ends after {MINUTES} minutes.",
        "<form method=post action='/sign-in'><input name=name aria-label=Name placeholder='Your name' required> <button>Sign in</button></form>",
        "<form method=post action='/sign-out'><button>Sign out</button> <a href='/me'>Who am I?</a></form>",
        rows(["Signed in now", "Ends in"], [[escape(s["user"]), f"{int(s['expires'] - now)} seconds"] for s in find("session", 50)], "Nobody"))
serve(render, None, api)
