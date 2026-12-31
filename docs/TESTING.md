# Testing report

What was run, when, and what came out. Everything here was really run, on 30
December 2026 (all times UTC), on a Windows 10 laptop with 14 GB of memory,
with Docker Desktop and WSL2. The automated tests ran on the final code. The
cluster checks ran during the day, some of them on earlier builds that were not
all repeated: turning the public URL off, and deleting an add-on object by
hand. Output is shortened. What could not be tested is at the
[end](#not-tested).

## Automated

| Command | Result |
| --- | --- |
| `make test`, `make lint` on the untouched code, before Phase 3 | Pass. Coverage: cli 89.8%, controller 85.1%, portal 83.1%, webhook 88.2% |
| Go tests with envtest, on the final code | Pass, coverage below |
| `go vet` and `golangci-lint run` on the final code | Pass, 0 issues |
| `tsc`, ESLint, web build and the page's 5 unit tests | Pass |
| `npm run test:browser` against the final build | Pass, 6 of 6 |
| `make test-e2e` on the final code | Pass, 10 of 10 |
| `make render-clouds` | Pass: only the provider config and the region differ |
| `helm lint dist/chart` | Pass |
| MockCloud's whole suite on `crossplane-support` at `dd54ab8` | Pass, 341 tests in 35 files |

```
internal/activity            coverage: 93.2% of statements
internal/cli                 coverage: 93.1% of statements
internal/controller          coverage: 86.0% of statements
internal/plan                coverage: 98.6% of statements
internal/portal              coverage: 85.5% of statements
internal/webhook/v1alpha1    coverage: 88.6% of statements
```

The same commands as in `make test` and `make lint` ran in a copy of the
repository on WSL's own disk, because the Windows drive is too slow for them.

### Where each promise is tested

| Promise | Test |
| --- | --- |
| Every refusal of the plan, through the webhook | "refuses what the plan refuses, naming the field" |
| Credentials stay the same across reconciles | "generates the password once and hands it over by reference only" |
| The record exists before anything is provisioned | "has a record before anything is provisioned" |
| It is complete after the environment is gone | "is complete after the environment is gone, and says how long it took" |
| An entry for every object, and no duplicates | "has one entry with its settings for every object, and none twice" |
| Nothing is lost if the controller stops between creating and recording | "loses nothing when the controller stops between creating and recording" |
| An edit names the user, the old and the new value | "tells who edited what, with old and new values but never a variable's value" |
| A forged "changed by" is overwritten | `environment_webhook_test.go`, "who did it"; "stamps who chose the cloud, whatever the client claims" |
| The manager starts without Gateway API, Crossplane and MockCloud | "names what is missing and builds nothing", and the bare cluster below |
| The cloud of an add-on never changes | "stays on its cloud when an admin chooses another one" |
| The portal runs with only its shipped ClusterRole | The whole portal suite |

### End to end

`make test-e2e` on its own kind cluster, `runway-test-e2e`, which was deleted
afterwards. The seventh case is the crash test: the lifetime runs out while the
controller is off. The last one kills the leader of two.

```
• [57.741 seconds]
• [28.635 seconds]
• [0.100 seconds]
• [0.125 seconds]
• [0.148 seconds]
• [18.907 seconds]
• [182.011 seconds]
• [19.833 seconds]
• [6.059 seconds]
• [115.965 seconds]
Ran 10 of 10 Specs in 517.115 seconds
SUCCESS! -- 10 Passed | 0 Failed | 0 Pending | 0 Skipped
PASS
ok  	github.com/pranjalbareth/runway/test/e2e	517.217s
E2EDONE 0
```

One assertion was changed on the way: a newer `kubectl` prints a warning to
stderr, which the helper mixed into the answer of `kubectl auth can-i`.

### The browser

```
Running 6 tests using 1 worker

  ok 1 [desktop] › tests\portal.spec.ts:37:1 › a person provisions, watches, extends, customizes and deletes (1.0m)
  ok 2 [desktop] › tests\portal.spec.ts:126:1 › an admin switches the cloud off, and templates that need it say so (3.1s)
  ok 3 [desktop] › tests\portal.spec.ts:146:1 › works with the keyboard alone, and lets only admins choose the cloud (1.1s)
  ok 4 [phone] › tests\portal.spec.ts:37:1 › a person provisions, watches, extends, customizes and deletes (1.0m)
  ok 5 [phone] › tests\portal.spec.ts:126:1 › an admin switches the cloud off, and templates that need it say so (11.9s)
  ok 6 [phone] › tests\portal.spec.ts:146:1 › works with the keyboard alone, and lets only admins choose the cloud (952ms)

  6 passed (2.6m)
```

## On the real `runway-dev` cluster

| Check | Result |
| --- | --- |
| `make dev-up` from nothing | Pass, 20m41s. An earlier try failed: the image build was cancelled while the cluster was busy. The script now builds the images first |
| `make dev-up` on top of itself | Pass, 2m20s |
| `make dev-up` on a stopped cluster | Pass, 7m28s |
| `make dev-down`, twice | Pass |
| `curl` reaches a public environment | Pass, 200. The first request to a cold program can take 1 to 10 seconds on this laptop |
| It stops when `publicURL` is turned off | Pass, 404 |
| A pod in another namespace cannot reach the environment | Pass, "timed out" |
| `tower`: a query with the injected variables | Pass |
| The composed Deployment and Service are named `postgres` | Pass |
| `cascade`: bucket and queue from inside the pod, with the injected variables only | Pass |
| Bucket and queues visible in MockCloud | Pass |
| A Service, an HTTPRoute and an add-on object deleted by hand come back | Pass |
| Stop MockCloud: offline, templates off with the reason, others unaffected | Pass, noticed after 16 s |
| Start MockCloud: everything comes back, and the log says "Repaired" | Pass |
| Lifetime ends while the controller is off, with public URL, bucket, queue and Postgres | Pass, nothing left but the records |
| Deleting leaves no bucket, queue or IAM user | Pass |
| Saved logs: readable by the owner, refused to somebody else | Pass |
| No variable value or credential in the record, events or controller log | Pass, 0 hits |

### Names and a query in `tower`

```
NAME                       READY   UP-TO-DATE   AVAILABLE   AGE
deployment.apps/postgres   1/1     1            1           105s
service/postgres   ClusterIP   10.96.97.173   <none>   5432/TCP   105s

$ psql -h postgres -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "select now(), 1+1 as two"
              now              | two
 2026-12-30 20:21:49.125702+00 |   2
```

### Bucket and queue from inside a pod of `cascade`

A small program that knows only the injected variables. The example's own
worker was paused, so that it could not take the message first.

```
S3 read back: hello from the pod
SQS sent: True
SQS received: proof-message
```

### MockCloud stopped and started

What the portal's catalog says about templates that need something:

```
== portal, MockCloud running
  beacon     {}
  cargo      {}
  cascade    {}
  hangar     {}
  squadron   {}
  tower      {}
== portal, MockCloud stopped
  beacon     {}
  cargo      {"missing": "The add-on \"bucket\" needs MockCloud, which is not available."}
  cascade    {"missing": "The add-on \"bucket\" needs MockCloud, which is not available."}
  hangar     {}
  squadron   {}
  tower      {}
== portal, MockCloud started again
  beacon     {}
  cargo      {}
  cascade    {}
  hangar     {}
  squadron   {}
  tower      {}
```

MockCloud keeps everything in memory, so a restart loses it. Crossplane makes
it again:

```
Dec 30 22:12:51  Failed     There is a problem with Queue "queue" on MockCloud: MockCloud did not answer
Dec 30 22:12:55  Failed     There is a problem with Bucket "bucket" on MockCloud: MockCloud did not answer
Dec 30 22:13:03  Repaired   IAM user "rw-proof-1367398783" on MockCloud was missing, so Runway created it again
Dec 30 22:13:03  Repaired   IAM policy "rw-proof-1367398783" on MockCloud was missing, so Runway created it again
Dec 30 22:13:04  Repaired   Access key "rw-proof-1367398783" on MockCloud was missing, so Runway created it again
Dec 30 22:13:06  Repaired   S3 bucket "rw-proof-1367398783" on MockCloud was missing, so Runway created it again
Dec 30 22:13:42  Repaired   SQS queue "rw-proof-1367398783" on MockCloud was missing, so Runway created it again
Dec 30 22:13:42  Ready      Everything is up after 51 seconds
Dec 30 22:13:54  Repaired   SQS queue "rw-proof-1367398783-dead" on MockCloud was missing, so Runway created it again
Dec 30 22:14:20  Ready      Everything is up after 38 seconds
```

### The lifetime ends while the controller is off

```
--- after both lifetimes ran out, controller still off
Wed Dec 30 21:06:53 UTC 2026
NAME       TEMPLATE   OWNER   PHASE   EXPIRES
lapse      cascade    carol   Ready   2026-12-30T21:06:30Z
lapse-db   tower      carol   Ready   2026-12-30T21:04:56Z
env-lapse      Active   9m23s
env-lapse-db   Active   7m57s
--- controller on
Wed Dec 30 21:06:54 UTC 2026
deployment.apps/runway-controller-manager scaled
environment.runway.pranjalbareth.github.io/lapse condition met
Wed Dec 30 21:08:41 UTC 2026
(nothing listed above: nothing left)
RECORD                      ENVIRONMENT        TEMPLATE   OWNER            ENDED          HOW       BY               LIVED
lapse-9327a16a              lapse              cascade    carol            Dec 30 21:08   Expired   runway           11m10s
lapse-db-aca841d1           lapse-db           tower      carol            Dec 30 21:08   Expired   runway           9m11s
```

### One environment from request to close

The whole log. Between ready and delete, a Service and an HTTPRoute were
deleted by hand, and alice made three changes.

```
$ kubectl runway activity story
Dec 30 21:42:25  Requested  alice asked for "story" from template cascade, for 1h
Dec 30 21:42:25  Created    Created Namespace "env-story", a private space for everything in this environment
Dec 30 21:42:25  Created    Created ResourceQuota "runway", which limits it to 500m CPU, 384Mi memory and 4 pods
Dec 30 21:42:25  Created    Created LimitRange "runway", which gives each container 125m CPU and 96Mi memory
Dec 30 21:42:25  Created    Created NetworkPolicy "runway", which only lets in pods in the same environment
Dec 30 21:42:25  Created    Created RoleBinding "runway-owner", which lets alice edit what is inside
Dec 30 21:42:25  Created    Created CloudAccess "cloud" on MockCloud, the request to Crossplane for a cloud user of its own
Dec 30 21:42:25  Created    Created Bucket "bucket" on MockCloud, the request to Crossplane for add-on "bucket"
Dec 30 21:42:25  Created    Created Queue "queue" on MockCloud, the request to Crossplane for add-on "queue"
Dec 30 21:42:27  Created    Created SQS queue "rw-story-5b8cbffd1e-dead" on MockCloud for add-on "queue"
Dec 30 21:42:27  Created    Created Secret "bucket", which holds connection details
Dec 30 21:42:29  Created    Created IAM user "rw-story-5b8cbffd1e" on MockCloud, which the programs log in as
Dec 30 21:42:29  Created    Created IAM policy "rw-story-5b8cbffd1e" on MockCloud, which limits them to this environment's own resources
Dec 30 21:42:29  Created    Created Access key "rw-story-5b8cbffd1e" on MockCloud, the programs' key
Dec 30 21:42:29  Created    Created S3 bucket "rw-story-5b8cbffd1e" on MockCloud for add-on "bucket"
Dec 30 21:42:32  Ready      IAM user "rw-story-5b8cbffd1e" on MockCloud is up after 1 second
Dec 30 21:42:33  Ready      IAM policy "rw-story-5b8cbffd1e" on MockCloud is up after 2 seconds
Dec 30 21:42:34  Ready      S3 bucket "rw-story-5b8cbffd1e" on MockCloud is up after 5 seconds
Dec 30 21:42:35  Ready      Bucket "bucket" on MockCloud is up after 9 seconds
Dec 30 21:42:54  Ready      SQS queue "rw-story-5b8cbffd1e-dead" on MockCloud is up after 26 seconds
Dec 30 21:42:54  Created    Created SQS queue "rw-story-5b8cbffd1e" on MockCloud for add-on "queue"
Dec 30 21:43:02  Repaired   Access key "rw-story-5b8cbffd1e" on MockCloud was missing, so Runway created it again
Dec 30 21:43:03  Created    Created Secret "cloud", which holds connection details
Dec 30 21:43:04  Ready      Access key "rw-story-5b8cbffd1e" on MockCloud is up after 2 seconds
Dec 30 21:43:04  Ready      CloudAccess "cloud" on MockCloud is up after 38 seconds
Dec 30 21:43:04  Ready      CloudAccess "cloud" on MockCloud is up after less than a second
Dec 30 21:43:19  Ready      SQS queue "rw-story-5b8cbffd1e" on MockCloud is up after 25 seconds
Dec 30 21:43:20  Ready      Queue "queue" on MockCloud is up after 54 seconds
Dec 30 21:43:20  Created    Created Secret "queue", which holds connection details
Dec 30 21:43:20  Created    Created Deployment "web" running python:3.13-alpine with 1 replica
Dec 30 21:43:20  Created    Created Service "web", an address inside the cluster on port 8080
Dec 30 21:43:20  Created    Created Deployment "worker" running python:3.13-alpine with 1 replica
Dec 30 21:43:20  Created    Created Service "worker", an address inside the cluster on port 8080
Dec 30 21:43:20  Created    Created NetworkPolicy "runway-public", which only lets in the public gateway on port 8080
Dec 30 21:43:20  Created    Created HTTPRoute "public", which sends story.runway.localhost to web on port 8080
Dec 30 21:43:21  Ready      HTTPRoute "public" is up after 1 second
Dec 30 21:43:35  Ready      Deployment "worker" is up after 16 seconds
Dec 30 21:44:05  Ready      Deployment "web" is up after 45 seconds
Dec 30 21:44:05  Ready      Everything is up after 1 minute 40 seconds
Dec 30 21:44:07  Repaired   Service "web" was missing, so Runway created it again
Dec 30 21:44:07  Repaired   HTTPRoute "public" was missing, so Runway created it again
Dec 30 21:44:07  Ready      HTTPRoute "public" is up after less than a second
Dec 30 21:44:07  Ready      Everything is up after less than a second
Dec 30 21:44:22  Extended   alice extended the lifetime from 1h to 1h30m; it now ends at 23:12 UTC
Dec 30 21:44:23  Edited     alice changed worker replicas from 1 to 2
Dec 30 21:44:23  Changed    Updated Deployment "worker": replicas from 1 to 2
Dec 30 21:44:25  Edited     alice changed web variables (set GREETING)
Dec 30 21:44:25  Changed    Updated Deployment "web": variables (added GREETING (plain))
Dec 30 21:44:47  Ready      Deployment "worker" is up after 24 seconds
Dec 30 21:45:05  Ready      Deployment "web" is up after 40 seconds
Dec 30 21:45:05  Ready      Everything is up after 42 seconds
Dec 30 21:45:10  Deleted    alice deleted "story"
Dec 30 21:45:10  Deleted    Removed Secret "bucket"
Dec 30 21:45:10  Deleted    Removed Secret "cloud"
Dec 30 21:45:12  Deleted    Removed Bucket "bucket" from MockCloud
Dec 30 21:45:12  Deleted    Removed Access key "rw-story-5b8cbffd1e" from MockCloud
Dec 30 21:45:12  Deleted    Removed Secret "queue"
Dec 30 21:45:14  Deleted    Removed IAM policy "rw-story-5b8cbffd1e" from MockCloud
Dec 30 21:45:14  Deleted    Removed S3 bucket "rw-story-5b8cbffd1e" from MockCloud
Dec 30 21:45:14  Deleted    Removed CloudAccess "cloud" from MockCloud
Dec 30 21:45:14  Deleted    Removed IAM user "rw-story-5b8cbffd1e" from MockCloud
Dec 30 21:45:57  Deleted    Removed Queue "queue" from MockCloud
Dec 30 21:45:57  Deleted    Removed SQS queue "rw-story-5b8cbffd1e-dead" from MockCloud
Dec 30 21:45:57  Deleted    Removed SQS queue "rw-story-5b8cbffd1e" from MockCloud
Dec 30 21:46:09  Deleted    Removed Deployment "web"
Dec 30 21:46:09  Deleted    Removed Deployment "worker"
Dec 30 21:46:09  Deleted    Removed Service "web"
Dec 30 21:46:09  Deleted    Removed Service "worker"
Dec 30 21:46:09  Deleted    Removed NetworkPolicy "runway"
Dec 30 21:46:09  Deleted    Removed RoleBinding "runway-owner"
Dec 30 21:46:09  Deleted    Removed NetworkPolicy "runway-public"
Dec 30 21:46:10  Deleted    Removed LimitRange "runway"
Dec 30 21:46:11  Deleted    Removed ResourceQuota "runway"
Dec 30 21:46:11  Deleted    Removed HTTPRoute "public"
Dec 30 21:46:12  Deleted    Removed Namespace "env-story"
Dec 30 21:46:12  Closed     Everything is gone after 1 minute 2 seconds
```

Each entry also holds its settings, start, end and duration. Two of the 76:

```
{"action":"Ready","object":{"kind":"SQS queue","name":"rw-story-5b8cbffd1e"},"backend":"mockcloud",
 "started":"2026-12-30T21:42:54Z","finished":"2026-12-30T21:43:19Z","duration":"25s",
 "config":{"arn":"arn:aws:sqs:us-east-1:000000000000:rw-story-5b8cbffd1e","region":"us-east-1",
   "failed messages":"after 3 tries to rw-story-5b8cbffd1e-dead (shortened)"}}

{"action":"Created","object":{"kind":"Deployment","name":"web"},"backend":"cluster","via":"runway",
 "started":"2026-12-30T21:43:20Z","reason":"The environment needs it",
 "config":{"image":"python:3.13-alpine","replicas":"1","port":"8080","cpu":"125m","memory":"96Mi",
   "variables":"BUCKET_NAME (from Secret bucket), AWS_REGION (from Secret cloud), ... ROLE (plain)"}}
```

At 21:43:02 the log says an access key was repaired although nobody touched it.
That was Crossplane's AWS provider: it created the key, could not save that
("the object has been modified"), and created another. Both are gone.

The saved container logs, for the owner and for somebody else:

```
$ kubectl runway archive --logs story --as alice
==> web <==
listening on 8080

==> worker <==
waiting for messages

$ kubectl runway archive --logs story --as mallory
Error: secrets "story-5e7dd874" is forbidden: User "mallory" cannot get resource "secrets" in API group "" in the namespace "runway-system"
```

## A cluster with neither Crossplane nor the Gateway API

On `runway-test-e2e`, with only cert-manager and Runway from the Helm chart. An
ordinary environment became Ready in 26 seconds. One that asked for a public
URL was told what is missing:

```
ConnectionMissing: A public URL needs the Gateway API, which is not installed in this cluster

kubernetes    Connected   The API server answers
public-urls   NotSetUp    The Gateway API is not installed
crossplane    NotSetUp    Crossplane, or Runway's add-ons for it, is not installed
mockcloud     NotSetUp    Crossplane's AWS provider is not installed
aws           NotSetUp    Crossplane's AWS provider is not installed
```

## The new templates and pages, 31 December 2026

Run after the catalog grew to 23 templates and the pages were redesigned. The
sections above are from the day before and describe the older pages.

| Check | Result |
| --- | --- |
| Webhook tests with envtest | Pass, 28 |
| Portal tests with envtest | Pass, 26 (1 skipped) |
| Controller tests with envtest | 61 of 62. "provisions, follows template edits, and expires on its own" timed out while the laptop was overloaded, then passed 3 of 3 alone |
| `tsc`, ESLint, web build, the page's 7 unit tests | Pass |
| `go vet`, `golangci-lint` (one package at a time) | Pass, 0 issues |
| `hack/dev/render-clouds.sh`, now with tables and topics | Pass, only the provider config, region and endpoint differ |
| `npm run test:browser` | Pass, 8 of 8 (4 at desktop size, 4 at phone size) |
| The 15 templates that use AWS services, their programs against a local MockCloud | Pass, 45 checks |
| `checkout`, `leaderboard`, `migration-rehearsal`, `rate-limiter`, `cascade` and `custom` in `runway-dev` | Pass, created, used and deleted |

A DynamoDB table first took 2 min 53 s to become ready. MockCloud did not report
`WarmThroughput`, and the provider seems to wait for it. With that added it took
19 s. The change is in MockCloud `656c009`, which `hack/versions.env` pins.

`make test-e2e` was **not** repeated after these changes.

## Not tested

- **Anything against real AWS.** There was no account, on purpose. `make
  cloud-aws` with a real key, the IAM policy in [aws.md](aws.md), costs and
  timing are **not tested against real AWS**.
- **GitHub sign-in** through oauth2-proxy needs a GitHub app. The headers it
  sends are tested, the proxy itself is not.
- **The 30 days** a record is kept were tested with a fake clock.
- **Other clusters than kind**, and other browsers than Chromium.
- **Many environments at the same time.** The laptop is too small for more than
  a few.
- **A quiet machine.** After a restart this laptop was overloaded for up to 20
  minutes. In that time a first browser run failed and connections went
  offline for a while. The passing runs were made after it had settled.
  One e2e run also failed when the laptop's disk was full and Docker stopped.
