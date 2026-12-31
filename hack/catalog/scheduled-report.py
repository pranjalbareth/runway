# The web part writes down sales. The reporter adds them up on a schedule and
# leaves a CSV file in the bucket.
EVERY = int(os.environ["EVERY"])
def report():
    while True:
        time.sleep(EVERY - time.time() % EVERY)
        try:
            sums = {}
            for s in find("sale", 1000): sums[s["what"]] = sums.get(s["what"], 0) + s["amount"]
            name = time.strftime("report-%Y%m%d-%H%M%S.csv", time.gmtime())
            put(name, ("product,total\n" + "".join(f"{k},{v}\n" for k, v in sorted(sums.items()))).encode())
            print("wrote", name, flush=True)
        except Exception as e:  # the cloud may be away for a moment
            print("trying again next time:", e, flush=True)
def api(method, path, headers, body):
    if method == "GET" and path.startswith("/report-"): return 200, get(path[1:]), {"Content-Type": "text/csv"}
def render(path):
    return page("Scheduled report", f"Add some sales. Every {EVERY} seconds a job adds them up and stores a CSV file in the bucket.",
        "<form method=post><select name=what aria-label=Product><option>Coffee<option>Tea<option>Cake</select> <input name=amount aria-label=Amount type=number min=1 value=5 required> <button>Sell</button></form>",
        rows(["Report"], [[f"<a href='/{escape(n)}'>{escape(n)}</a>"] for n in sorted(names(), reverse=True)[:10]], "The first report comes soon"),
        "<h2>Last sales</h2>", rows(["Product", "Amount"], [[escape(s["what"]), s["amount"]] for s in find("sale", 10)]), AGAIN)
def act(form): save("sale", f"{int(time.time() * 1000)}-{uuid.uuid4().hex[:4]}", what=form["what"], amount=int(form["amount"]))
if os.environ["ROLE"] == "reporter":
    report()
serve(render, act, api)
