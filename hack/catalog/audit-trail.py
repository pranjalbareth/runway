# Each action is announced once and filed under its day in the bucket. Nothing
# here changes or deletes a file that was written.
def act(form): publish(json.dumps({"who": form["who"], "did": form["did"], "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}))
def handle(text, message):
    put(f"{json.loads(text)['at'][:10]}/{int(time.time() * 1000)}-{message['MessageId'][:8]}.json", text.encode())
def render(path):
    seen = [json.loads(get(n)) for n in sorted(names(), reverse=True)[:20]]
    return page("Audit trail", "Who did what, and when. Every action becomes an event, and a worker files it in the bucket under its day.",
        "<form method=post><input name=who aria-label=Who value=ada required> <select name=did aria-label=Action><option>signed in<option>changed a price<option>deleted a customer</select> <button>Do it</button></form>",
        rows(["When", "Who", "What"], [[escape(e["at"]), escape(e["who"]), escape(e["did"])] for e in seen]), AGAIN)
if os.environ["ROLE"] == "worker":
    work(handle)
serve(render, act)
