def bucket(key=""):
    name = os.environ["BUCKET_NAME"]
    base = f"{ENDPOINT}/{name}" if ENDPOINT else f"https://{name}.s3.{REGION}.amazonaws.com"
    return f"{base}/{urllib.parse.quote(key)}"
def put(key, body): call("s3", "PUT", bucket(key), body)
def get(key): return call("s3", "GET", bucket(key))
def names():
    tree = ElementTree.fromstring(call("s3", "GET", bucket() + "?list-type=2"))
    return [e.text for e in tree.iter() if e.tag.endswith("}Key") or e.tag == "Key"]
