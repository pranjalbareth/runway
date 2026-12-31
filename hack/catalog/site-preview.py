# Serves a static site from the bucket, like S3 behind a CDN. Copy the output of
# a build into the bucket, or change a page here.
import mimetypes
START = "<!doctype html>\n<title>Preview</title>\n<h1>Hello from the bucket</h1>\n<p>Change me on the start page.</p>"
def api(method, path, headers, body):
    if method != "GET" or not path.startswith("/site/"): return None
    key = urllib.parse.unquote(urllib.parse.urlsplit(path).path[6:]) or "index.html"
    try: return 200, get(key), {"Content-Type": mimetypes.guess_type(key)[0] or "application/octet-stream", "Cache-Control": "no-store"}
    except urllib.error.HTTPError as e:
        if e.code == 404: return 404, {"error": f"there is no {key} in the bucket"}, {}
        raise
def render(path):
    files = sorted(names())
    if not files:
        put("index.html", START.encode())
        files = ["index.html"]
    return page("Site preview", "Show a colleague the site before it is live. The files are in the bucket <code>" + escape(os.environ["BUCKET_NAME"]) + "</code>.",
        "<p><a href='/site/'>Open the site</a></p>", rows(["Files"], [[f"<a href='/site/{urllib.parse.quote(n)}'>{escape(n)}</a>"] for n in files]),
        "<h2>Change a page</h2><form method=post><input name=name aria-label=File value=index.html required><textarea name=text rows=8 aria-label=Content required>" + escape(START) + "</textarea><button>Save</button></form>")
def act(form): put(form["name"], form["text"].encode())
serve(render, act, api)
