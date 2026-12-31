# A sorted set in Redis keeps everybody in order, however many there are.
def render(path):
    flat = redis("ZREVRANGE", "scores", 0, 9, "WITHSCORES")
    best = [[n + 1, escape(name), score] for n, (name, score) in enumerate(zip(flat[::2], flat[1::2]))]
    return page("Leaderboard", "Add points and watch the order change. Redis sorts while it writes.",
        "<form method=post><input name=name aria-label=Player placeholder=Player required> <input name=points aria-label=Points type=number value=10 required> <button>Add points</button></form>",
        rows(["", "Player", "Points"], best, "Nobody has points yet"), AGAIN)
def act(form): redis("ZINCRBY", "scores", int(form["points"]), form["name"])
serve(render, act)
