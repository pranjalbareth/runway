# The few calls to S3 and SQS these examples need, signed by hand, so that
# they run on a plain Python image. Use boto3 in a real program: it reads the
# same variables.
import datetime, hashlib, hmac, json, os, signal, sys, urllib.error, urllib.parse, urllib.request
from xml.etree import ElementTree

REGION, ENDPOINT = os.environ["AWS_REGION"], os.environ.get("AWS_ENDPOINT_URL")

def call(service, method, url, body=b"", headers=None):
    at = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    u, digest = urllib.parse.urlsplit(url), hashlib.sha256(body).hexdigest()
    h = {"host": u.netloc, "x-amz-date": at, "x-amz-content-sha256": digest, **(headers or {})}
    names = ";".join(sorted(h))
    asked = "\n".join([method, u.path or "/", u.query, *(f"{k}:{h[k]}" for k in sorted(h)), "", names, digest])
    scope = f"{at[:8]}/{REGION}/{service}/aws4_request"
    text = "\n".join(["AWS4-HMAC-SHA256", at, scope, hashlib.sha256(asked.encode()).hexdigest()])
    key = ("AWS4" + os.environ["AWS_SECRET_ACCESS_KEY"]).encode()
    for part in scope.split("/"):
        key = hmac.new(key, part.encode(), hashlib.sha256).digest()
    h["authorization"] = (f"AWS4-HMAC-SHA256 Credential={os.environ['AWS_ACCESS_KEY_ID']}/{scope}, "
        f"SignedHeaders={names}, Signature={hmac.new(key, text.encode(), hashlib.sha256).hexdigest()}")
    with urllib.request.urlopen(urllib.request.Request(url, body or None, h, method=method), timeout=30) as r:
        return r.read()

def bucket(key=""):
    name = os.environ["BUCKET_NAME"]
    base = f"{ENDPOINT}/{name}" if ENDPOINT else f"https://{name}.s3.{REGION}.amazonaws.com"
    return f"{base}/{urllib.parse.quote(key)}"
def put(key, body): call("s3", "PUT", bucket(key), body)
def get(key): return call("s3", "GET", bucket(key))
def names():
    tree = ElementTree.fromstring(call("s3", "GET", bucket() + "?list-type=2"))
    return [e.text for e in tree.iter() if e.tag.endswith("}Key") or e.tag == "Key"]
def queue(action, **fields):
    body = json.dumps({"QueueUrl": os.environ["QUEUE_URL"], **fields}).encode()
    out = call("sqs", "POST", ENDPOINT or f"https://sqs.{REGION}.amazonaws.com/", body,
        {"content-type": "application/x-amz-json-1.0", "x-amz-target": "AmazonSQS." + action})
    return json.loads(out or b"{}")
signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
