import time
def table(action, **fields):
    return ask("dynamodb", "DynamoDB_20120810." + action, TableName=os.environ["TABLE_NAME"], **fields)
def pack(**item): return {k: {"N": str(v)} if isinstance(v, (int, float)) else {"S": str(v)} for k, v in item.items()}
def unpack(item): return {k: v["S"] if "S" in v else float(v["N"]) if "." in v["N"] else int(v["N"]) for k, v in item.items()}
# DynamoDB removes an expired item some time later, so it may still be there.
def alive(item): return bool(item) and item.get("expires", time.time() + 1) > time.time()
def save(pk, sk, **item): table("PutItem", Item=pack(pk=pk, sk=sk, **item))
def load(pk, sk):
    item = unpack(table("GetItem", Key=pack(pk=pk, sk=sk), ConsistentRead=True).get("Item", {}))
    return item if alive(item) else None
def find(pk, limit=20):  # the newest first, if sk starts with the time
    found = table("Query", KeyConditionExpression="pk = :pk", ExpressionAttributeValues=pack(**{":pk": pk}), ScanIndexForward=False, Limit=limit)
    return [i for i in map(unpack, found["Items"]) if alive(i)]
def drop(pk, sk): table("DeleteItem", Key=pack(pk=pk, sk=sk))
def add(pk, sk, field, n=1):  # counts in one step, so that two requests at once are both counted
    table("UpdateItem", Key=pack(pk=pk, sk=sk), UpdateExpression="ADD #f :n", ExpressionAttributeNames={"#f": field}, ExpressionAttributeValues=pack(**{":n": n}))
