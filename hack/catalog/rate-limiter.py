# Counts the requests of each caller in Redis, so all replicas share one count.
import time
LIMIT, WINDOW = int(os.environ["LIMIT"]), int(os.environ["WINDOW"])
def api(method, path, headers, body):
    if path != "/api": return None
    caller = headers.get("X-Api-Key", "nobody")[:64]
    slot = int(time.time()) // WINDOW
    used = redis("INCR", f"{caller}:{slot}")
    if used == 1: redis("EXPIRE", f"{caller}:{slot}", WINDOW)
    wait = WINDOW - int(time.time()) % WINDOW
    more = {"X-RateLimit-Limit": str(LIMIT), "X-RateLimit-Remaining": str(max(0, LIMIT - used))}
    if used > LIMIT: return 429, {"error": "too many requests", "try_again_in": wait}, {**more, "Retry-After": str(wait)}
    return 200, {"hello": caller, "left": LIMIT - used}, more
def render(path):
    return page("Rate limiter", f"Each API key may ask {LIMIT} times in {WINDOW} seconds. After that the answer is 429, with the time to wait.",
        "<form onsubmit='go(event)'><input id=key aria-label=Key value=demo> <button>Send 5 requests</button></form><pre id=out>curl -i HOST/api -H 'X-Api-Key: demo'</pre>",
        "<script>async function go(e){e.preventDefault();let t='';for(let i=0;i<5;i++){const r=await fetch('/api',{headers:{'X-Api-Key':key.value}});t+=r.status+' '+await r.text()}out.textContent=t}</script>")
serve(render, None, api)
