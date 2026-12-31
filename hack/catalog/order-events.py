# The shop announces an order and does not know who listens. The topic puts a
# copy into the queue of the mail worker. Another listener needs no change here.
def act(form): publish(json.dumps({"event": "OrderPlaced", "id": uuid.uuid4().hex[:8], "item": form["item"]}))
def handle(text, message):
    order = json.loads(text)
    save("mail", f"{int(time.time() * 1000)}-{order['id']}", text=f"Thank you for order {order['id']}: {order['item']}")
def render(path):
    return page("Order events", "Place an order. The shop publishes an event to an SNS topic, a queue gets it, and a worker writes the confirmation.",
        "<form method=post><input name=item aria-label=Item value='A paper plane' required> <button>Place the order</button></form>",
        rows(["Confirmations"], [[escape(m["text"])] for m in find("mail")]), AGAIN)
if os.environ["ROLE"] == "worker":
    work(handle)
serve(render, act)
