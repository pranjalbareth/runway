# The few calls to AWS this example needs, signed by hand, so that it runs on
# a plain Python image. Use boto3 in a real program: it reads the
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
def ask(service, target, **fields):
    out = call(service, "POST", ENDPOINT or f"https://{service}.{REGION}.amazonaws.com/", json.dumps(fields).encode(),
        {"content-type": "application/x-amz-json-1.0", "x-amz-target": target})
    return json.loads(out or b"{}")
signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
