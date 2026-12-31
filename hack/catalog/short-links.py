# One item per link. The counter goes up in the same table.
import secrets
def render(path):
    host = "<a href='/{0}'>/{0}</a>"
    return page("Short links", "Paste a long address and get a short one. DynamoDB finds it again by its key and counts the clicks.",
        "<form method=post><input name=url type=url aria-label=Address size=40 placeholder='https://example.com/a/long/address' required> <button>Shorten</button></form>",
        rows(["Short", "Goes to", "Clicks"], [[host.format(escape(l["sk"])), escape(l["url"]), l["hits"]] for l in find("link", 50)]))
def act(form):
    if not form["url"].startswith(("http://", "https://")): raise ValueError("only http and https addresses")
    save("link", secrets.token_urlsafe(4), url=form["url"], hits=0)
def api(method, path, headers, body):
    link = method == "GET" and len(path) > 1 and load("link", path[1:])
    if link:
        add("link", link["sk"], "hits")
        return 302, b"", {"Location": link["url"]}
serve(render, act, api)
