# The file goes to the bucket and only its name goes through the queue, because
# a message has a size limit. The worker reads it row by row.
import csv, io
EXAMPLE = "email,name\nada@example.com,Ada\ngrace@example.com,Grace\nnot an address,Nobody"
def act(form):
    key = f"{int(time.time())}-{uuid.uuid4().hex[:6]}.csv"
    put(key, form["csv"].encode())
    save("import", key, state="waiting", good=0, bad=0)
    queue("SendMessage", MessageBody=key)
def handle(key, message):
    good, bad = 0, []
    for number, row in enumerate(csv.DictReader(io.StringIO(get(key).decode())), 2):
        if "@" in (row.get("email") or ""):
            save("person", row["email"].strip().lower(), name=row.get("name") or "")
            good += 1
        else: bad.append(str(number))
    save("import", key, state="line " + ", ".join(bad[:20]) + " has no address" if bad else "done", good=good, bad=len(bad))
def render(path):
    return page("CSV import", "Paste a list of people. A worker checks every row, saves the good ones and says which are wrong.",
        f"<form method=post><textarea name=csv rows=5 aria-label=CSV required>{EXAMPLE}</textarea> <button>Import</button></form>",
        rows(["File", "Saved", "Wrong", "Result"], [[escape(i["sk"]), i["good"], i["bad"], escape(i["state"])] for i in find("import", 10)], "No import yet"),
        "<h2>People</h2>", rows(["Address", "Name"], [[escape(p["sk"]), escape(p["name"])] for p in find("person", 50)]), AGAIN)
if os.environ["ROLE"] == "worker":
    work(handle)
serve(render, act)
