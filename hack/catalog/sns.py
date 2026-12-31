def publish(text):
    body = urllib.parse.urlencode({"Action": "Publish", "Version": "2010-03-31", "TopicArn": os.environ["TOPIC_ARN"], "Message": text})
    call("sns", "POST", ENDPOINT or f"https://sns.{REGION}.amazonaws.com/", body.encode(), {"content-type": "application/x-www-form-urlencoded"})
