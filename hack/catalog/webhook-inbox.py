# The sender gets its answer at once. A worker does the slow part. If the same
# delivery arrives twice, which every sender does sometimes, it is stored once.
def api(method, path, headers, body):
    if method != "POST" or not path.startswith("/hooks/"): return None
    key = headers.get("X-Delivery") or headers.get("X-GitHub-Delivery") or uuid.uuid4().hex
    queue("SendMessage", MessageBody=json.dumps({"from": path[7:47], "key": key, "text": body.decode(errors="replace")[:100000]}))
    return 202, {"accepted": key}, {}
def handle(text, message):
    m = json.loads(text)
    save("hook", m["key"], sender=m["from"], text=m["text"], at=int(int(message["Attributes"]["SentTimestamp"]) / 1000) if "Attributes" in message else int(time.time()))
def render(path):
    got = sorted(find("hook", 100), key=lambda h: -h["at"])[:20]
    return page("Webhook inbox", "Point GitHub, Stripe or anything else at this address, followed by <code>/hooks/NAME</code>. Nothing is lost while the worker is busy or away.",
        "<pre>curl HOST/hooks/github -H 'X-Delivery: 1' -d '{\"action\": \"opened\"}'</pre><form method=post><button>Send a test event</button></form>",
        rows(["From", "When (UTC)", "What"], [[escape(h["sender"]), time.strftime("%H:%M:%S", time.gmtime(h["at"])), f"<code>{escape(h['text'][:300])}</code>"] for h in got]), AGAIN)
def act(form): api("POST", "/hooks/test", {}, json.dumps({"action": "test", "number": uuid.uuid4().hex[:4]}).encode())
if os.environ["ROLE"] == "worker":
    work(handle)
serve(render, act, api)
