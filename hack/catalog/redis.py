# Speaks the simple protocol of Redis. Use the redis package in a real program.
import json, os, signal, socket, sys
def redis(*words):
    with socket.create_connection((os.environ["CACHE_HOST"], 6379), 3) as s:
        s.sendall(f"*{len(words)}\r\n".encode() + b"".join(b"$%d\r\n%s\r\n" % (len(w), w) for w in (str(w).encode() for w in words)))
        return answer(s.makefile("rb"))
def answer(f):
    kind, rest = (line := f.readline().rstrip())[:1], line[1:].decode()
    if kind == b"-": raise OSError(rest)
    if kind == b":": return int(rest)
    if kind == b"$": return None if rest == "-1" else f.read(int(rest) + 2)[:-2].decode()
    if kind == b"*": return [answer(f) for _ in range(int(rest))]
    return rest
signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
