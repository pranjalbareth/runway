# Other programs read GET /flags. People use the page.
def flags(): return {f["sk"]: f["state"] == "on" for f in sorted(find("flag", 100), key=lambda f: f["sk"])}
def render(path):
    button = "<form method=post><input type=hidden name=name value='{0}'><input type=hidden name=state value={1}><button>Turn {1}</button></form>"
    return page("Feature flags", "Switch parts of an app on and off without a new release. Programs ask <a href='/flags'>/flags</a>.",
        "<form method=post><input name=name aria-label=Flag pattern='[a-z0-9-]+' placeholder='new-checkout' required><input type=hidden name=state value=off> <button>Add a flag</button></form>",
        rows(["Flag", "State", ""], [[escape(n), "<b>on</b>" if on else "off", button.format(escape(n, True), "off" if on else "on")] for n, on in flags().items()]))
def act(form):
    save("flag", form["name"], state="on" if form["state"] == "on" else "off")
def api(method, path, headers, body):
    if method == "GET" and path == "/flags": return 200, flags(), {"Cache-Control": "no-store"}
for name in filter(None, os.environ["FLAGS"].split(",")):
    try:
        if not load("flag", name): save("flag", name, state="off")
    except Exception as e: print("could not add the first flags:", e, flush=True)
serve(render, act, api)
