# A small shop with every part of the cloud. The order is saved, announced on the
# topic and queued. The worker writes the invoice and marks the order as paid.
def act(form):
    key = f"{int(time.time() * 1000)}-{uuid.uuid4().hex[:4]}"
    save("order", key, item=form["item"], price=PRICES[form["item"]], state="waiting for payment")
    publish(json.dumps({"event": "OrderPlaced", "order": key}))
PRICES = {"Paper plane": 3, "Model glider": 24, "Kite": 15}
def handle(text, message):
    key = json.loads(text)["order"]
    order = load("order", key)
    if not order or order["state"] == "paid": return  # a message can arrive twice
    put(f"invoice-{key}.txt", f"Invoice {key}\n{order['item']}: {order['price']} EUR\nPaid. Thank you.\n".encode())
    save("order", key, item=order["item"], price=order["price"], state="paid")
def api(method, path, headers, body):
    if method == "GET" and path.startswith("/invoice-"): return 200, get(path[1:]), {"Content-Type": "text/plain; charset=utf-8"}
def render(path):
    bill = lambda o: f"<a href='/invoice-{o['sk']}.txt'>Invoice</a>" if o["state"] == "paid" else ""
    return page("Checkout", "Buy something. DynamoDB keeps the order, SNS announces it, SQS holds it for the worker, and the invoice lands in S3.",
        "<form method=post><select name=item aria-label=Item>" + "".join(f"<option value='{n}'>{n}, {p} EUR" for n, p in PRICES.items()) + "</select> <button>Buy</button></form>",
        rows(["Order", "Item", "State", ""], [[o["sk"][-4:], escape(o["item"]), o["state"], bill(o)] for o in find("order")], "No orders yet"), AGAIN)
if os.environ["ROLE"] == "worker":
    work(handle)
serve(render, act, api)
