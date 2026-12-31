# One program with two jobs. The web part puts a text into the queue. The
# worker takes it out, works on it and stores the result in the bucket.
def render(path):
    done = [[f"<code>{escape(get(n).decode())}</code>"] for n in sorted(names(), reverse=True)[:20]]
    return page("Cascade", "Send a text through the queue. A worker turns it around and stores it in the bucket. "
        "The queue is empty again within moments: a message is deleted once the work is done.",
        "<form method=post><input name=text aria-label=Text placeholder='Any text' required> <button>Send</button></form>", rows(["Results"], done), AGAIN)
def act(form):
    queue("SendMessage", MessageBody=form["text"])
    print("sent a message", flush=True)
def handle(text, message):
    put(f"{int(time.time())}-{uuid.uuid4().hex[:6]}", f"{text} -> {text[::-1]}".encode())
if os.environ["ROLE"] == "worker":
    work(handle)
serve(render, act)
