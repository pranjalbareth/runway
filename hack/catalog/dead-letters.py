# A job that keeps failing must not block the others or get lost. SQS moves it
# to the dead-letter queue, where somebody can look at it and send it again.
DEAD = os.environ["QUEUE_URL"] + "-dead"
def send(name, broken): queue("SendMessage", MessageBody=json.dumps({"job": name, "broken": broken}))
def handle(text, message):
    job = json.loads(text)
    if job["broken"]: raise ValueError(f"{job['job']} hit the bug")
    save("done", f"{int(time.time() * 1000)}", job=job["job"])
def count(url): return queue("GetQueueAttributes", QueueUrl=url, AttributeNames=["All"])["Attributes"]
def render(path):
    dead = int(count(DEAD)["ApproximateNumberOfMessages"])
    here = count(os.environ["QUEUE_URL"])
    waiting = int(here["ApproximateNumberOfMessages"]) + int(here["ApproximateNumberOfMessagesNotVisible"])
    return page("Dead letters", "Send a job that works and one that hits a bug. The second is tried a few times, a few seconds apart, and then put aside.",
        "<form method=post><input name=job aria-label=Job value='resize photo'> <label><input type=checkbox name=broken> hits a bug</label> <button>Send the job</button></form>",
        rows(["Being tried", "Put aside"], [[waiting, dead]]),
        "<form method=post><button name=again value=yes>The bug is fixed: send them again</button></form>" if dead else "",
        rows(["Finished jobs"], [[escape(d["job"])] for d in find("done")]), AGAIN)
def act(form):
    if "again" not in form: return send(form.get("job", "job"), "broken" in form)
    while found := queue("ReceiveMessage", QueueUrl=DEAD, MaxNumberOfMessages=10).get("Messages", []):
        for m in found:
            send(json.loads(m["Body"])["job"], False)
            queue("DeleteMessage", QueueUrl=DEAD, ReceiptHandle=m["ReceiptHandle"])
if os.environ["ROLE"] == "worker":
    work(handle, VisibilityTimeout=3)  # so a failed job is tried again after 3 seconds
serve(render, act)
