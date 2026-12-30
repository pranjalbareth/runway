# One program with two jobs. The web part puts a text into the queue. The
# worker takes it out, works on it and stores the result in the bucket.
import time, uuid
def render(path):
    done = "".join(f"<li><code>{html.escape(get(n).decode())}</code>" for n in sorted(names(), reverse=True)[:20])
    return ("<h1>Cascade</h1><p>Send a text through the queue. A worker turns it around and stores it in the bucket.</p>"
        "<form method=post><input name=text placeholder='Any text' required> <button>Send</button></form>"
        f"<ul>{done or '<li>No results yet'}</ul><p><a href='/'>Look again</a>")
def act(form):
    queue("SendMessage", MessageBody=form["text"])
    print("sent a message", flush=True)
def work():
    print("waiting for messages", flush=True)
    while True:
        try:
            for m in queue("ReceiveMessage", WaitTimeSeconds=5, MaxNumberOfMessages=5).get("Messages", []):
                put(f"{int(time.time())}-{uuid.uuid4().hex[:6]}", f"{m['Body']} -> {m['Body'][::-1]}".encode())
                queue("DeleteMessage", ReceiptHandle=m["ReceiptHandle"])
                print("worked on a message", flush=True)
        except Exception as e:  # the cloud may be away for a moment
            print("trying again:", e, flush=True)
            time.sleep(3)
if os.environ["ROLE"] == "worker":
    work()
serve(render, act)
