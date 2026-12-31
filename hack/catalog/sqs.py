import time
def queue(action, **fields):
    return ask("sqs", "AmazonSQS." + action, **{"QueueUrl": os.environ["QUEUE_URL"], **fields})
def work(handle, **options):
    print("waiting for messages", flush=True)
    while True:
        try:
            for m in queue("ReceiveMessage", WaitTimeSeconds=5, MaxNumberOfMessages=5, **options).get("Messages", []):
                try:
                    handle(m["Body"], m)
                except Exception as e:  # not deleted, so it comes back, and ends up in the dead-letter queue
                    print("could not work on a message:", e, flush=True)
                    continue
                queue("DeleteMessage", ReceiptHandle=m["ReceiptHandle"])
                print("worked on a message", flush=True)
        except Exception as e:  # the cloud may be away for a moment
            print("trying again:", e, flush=True)
            time.sleep(3)
