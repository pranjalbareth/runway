def render(path):
    if path.startswith("/file/"):
        return f"<p><a href='/'>Back</a><pre>{html.escape(get(urllib.parse.unquote(path[6:])).decode(errors='replace'))}</pre>"
    files = "".join(f"<li><a href='/file/{urllib.parse.quote(n)}'>{html.escape(n)}</a>" for n in names())
    return (f"<h1>Cargo</h1><p>Files in the bucket <code>{os.environ['BUCKET_NAME']}</code></p>"
        f"<form method=post><input name=name placeholder='notes.txt' required> <input name=text placeholder='What is in it' required> "
        f"<button>Store</button></form><ul>{files or '<li>Nothing stored yet'}</ul>")
def act(form):
    put(form["name"], form["text"].encode())
    print("stored", form["name"], flush=True)
serve(render, act)
