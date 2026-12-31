# Create, read, update and delete, as JSON. The page only shows how to ask.
def api(method, path, headers, body):
    if path != "/notes" and not path.startswith("/notes/"): return None
    key = path[7:]
    if not key and method == "GET": return 200, [show(n) for n in find("note", 100)], {}
    if not key and method != "POST": return 405, {"error": "use GET or POST"}, {}
    note = load("note", key) if key else {"sk": f"{int(time.time())}-{uuid.uuid4().hex[:6]}"}
    if not note: return 404, {"error": "there is no such note"}, {}
    if method == "GET": return 200, show(note), {}
    if method == "DELETE":
        drop("note", key)
        return 204, b"", {}
    try: text = str(json.loads(body)["text"])
    except (ValueError, KeyError, TypeError): return 400, {"error": "send JSON with a text, like {\"text\": \"hello\"}"}, {}
    save("note", note["sk"], text=text)
    return 200 if key else 201, show({**note, "text": text}), {}
def show(note): return {"id": note["sk"], "text": note["text"]}
def render(path):
    return page("REST API", "Notes as JSON, stored in DynamoDB. Use this address in place of HOST.",
        "<pre>curl HOST/notes\ncurl HOST/notes -d '{\"text\": \"hello\"}'\ncurl HOST/notes/ID\ncurl -X PUT HOST/notes/ID -d '{\"text\": \"changed\"}'\ncurl -X DELETE HOST/notes/ID</pre>",
        "<form method=post><input name=text aria-label=Note placeholder='A note' required> <button>Add a note</button> <a href='/notes'>See the JSON</a></form>",
        rows(["ID", "Text"], [[f"<a href='/notes/{escape(n['sk'])}'>{escape(n['sk'])}</a>", escape(n["text"])] for n in find("note")]))
def act(form): api("POST", "/notes", {}, json.dumps({"text": form["text"]}).encode())
serve(render, act, api)
