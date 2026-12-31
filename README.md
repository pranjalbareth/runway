# Runway

Runway is a small developer platform inside Kubernetes. You pick a template from a catalog, and Runway builds a private environment for you: the programs, a database, a bucket, a queue, a table or a topic, and a public address if you want one. It writes down every step in plain sentences. When the time is up it removes everything, even if it was not running at that moment.

It has four parts:

- **The operator** creates, repairs and deletes everything. It is the only part that changes the cluster.
- **Admission** (CEL policies and webhooks) decides what is allowed: limits, ownership, valid choices.
- **The activity log** says what Runway did, to what, for whom and why. It outlives the environment by 30 days.
- **The portal** is a web page over the Kubernetes API. It stores nothing and may do nothing except act as the signed-in user.

```yaml
apiVersion: runway.pranjalbareth.github.io/v1alpha1
kind: Environment
metadata:
  name: pr-1423
spec:
  template: cargo
  size: small
  publicURL: true
  ttl: 8h
```

```console
$ kubectl runway activity pr-1423
Requested  alice asked for "pr-1423" from template cargo, size small, for 8h
Created    Created Namespace "env-pr-1423", a private space for everything in this environment
Created    Created S3 bucket "rw-pr-1423-x7k2" on MockCloud for add-on "bucket"
Ready      Everything is up after 41 seconds
```

## Why it exists

[Runway v0](https://github.com/pranjalbareth/runway-v0) was a Node.js app that destroyed environments with `setTimeout`. When the process restarted, every timer was gone and expired environments lived forever. The fix there was to check a stored `expires_at` on boot.

That fix is the whole idea behind a Kubernetes controller, so this version is built as one. There is no timer. Expiry is a fact computed from the object (`creationTimestamp + spec.ttl`), and every reconcile checks it. A controller that was down for an hour deletes everything that expired in that hour on its first pass.

In production you would use [vcluster](https://www.vcluster.com/), [Okteto](https://www.okteto.com/) or Argo CD ApplicationSets with pull-request generators, with [Backstage](https://backstage.io/) in front. Runway is small on purpose. It shows how a level-triggered controller with finalizers, admission, crash-safe expiry, an honest log and a portal without rights is built, in code you can read.

### Compared with v0

| | v0 | This version | Why |
| --- | --- | --- | --- |
| Expiry | `setTimeout` | Computed on every reconcile | A restart loses nothing |
| State | SQLite | Kubernetes objects | One source of truth, with access control and watches |
| Cloud resources | Terraform | Crossplane | It keeps checking and repairs what is lost, instead of running once |
| Containers | Docker on one machine | Kubernetes | Isolation, limits, and restarts |
| Plugins page | Looked for environment variables | [Connections](#connections), checked by a real call | "Connected" has to mean that it works |
| Carried over | Templates with a clear description and a list of what they create, offered only when what they need is there | The same | It was a good idea |
| Dropped | EC2, Lambda and EventBridge templates | | They need far more cloud than an environment platform has to show |

## Try it

You need Docker with about 8 GB of memory, `kubectl`, `helm` and Go. Everything else is pinned in [hack/versions.env](hack/versions.env).

```sh
make dev-up        # a kind cluster with everything in it; the first time takes 15 to 30 minutes
```

| | |
| --- | --- |
| Portal | http://localhost:8090, sign in with any name |
| Public URLs | `http://<environment>.runway.localhost:8080` |
| MockCloud's console | http://localhost:4567 |

Or without the page:

```sh
export KUBECONFIG=$PWD/.kube/config
make build-plugin && export PATH=$PWD/bin:$PATH
kubectl runway templates
kubectl runway create shop --template cascade --ttl 2h --public-url
kubectl runway activity shop -f
```

`make dev-up` can be run again at any time; it only changes what is different. `make dev-down` removes the cluster.

### The catalog

Each one is a small working program for something developers ask for often.

| Template | What it is for | Made of |
| --- | --- | --- |
| `beacon` | A static site | nginx |
| `hangar` | Web, API and cache | Redis |
| `squadron` | A gateway and two services | nginx, Python |
| `rest-api` | A JSON API without a database server | DynamoDB |
| `short-links` | Short addresses that count their clicks | DynamoDB |
| `feature-flags` | Switch features without a release | DynamoDB |
| `rate-limiter` | So many requests per key and minute | Redis |
| `tower` | Web, API and worker on a database | Postgres |
| `migration-rehearsal` | Try a schema change on 10,000 rows first | Postgres |
| `login-sessions` | Logins that survive restarts and end by themselves | DynamoDB |
| `leaderboard` | Who is ahead, right now | Redis |
| `cargo` | Files in a bucket | S3 |
| `file-sharing` | Links that end by themselves | S3, DynamoDB |
| `site-preview` | Show a static site before it is live | S3 |
| `scheduled-report` | A job that writes a CSV file on a schedule | DynamoDB, S3 |
| `cascade` | Hand slow work to a worker | SQS, S3 |
| `webhook-inbox` | Receive webhooks without losing or repeating one | SQS, DynamoDB |
| `dead-letters` | Retries, and what to do with jobs that keep failing | SQS, DynamoDB |
| `csv-import` | Upload a list, check every row | S3, SQS, DynamoDB |
| `order-events` | Announce an event, let others react | SNS, SQS, DynamoDB |
| `audit-trail` | Who did what, filed by day | SNS, SQS, S3 |
| `checkout` | A small shop with all of it | DynamoDB, SNS, SQS, S3 |
| `custom` | Your own images and any add-ons | What you pick |

Postgres needs Crossplane. S3, SQS, DynamoDB and SNS need Crossplane and a cloud, which on a laptop is MockCloud.

If nothing fits, `custom` runs up to four images of your own:

```sh
kubectl runway create shop --template custom --image web=ghcr.io/acme/shop:1.4 --port web=3000 --addons postgres,queue
```

### Without the extras

Runway itself needs only cert-manager. Templates without add-ons work on any cluster:

```sh
make docker-build IMG=runway:dev
kind load docker-image runway:dev --name <cluster>
make deploy IMG=runway:dev
kubectl apply -f config/catalog/beacon.yaml
```

Or with Helm: `helm install runway dist/chart -n runway-system --create-namespace --set manager.image.repository=runway --set manager.image.tag=dev`.

### AWS

`make cloud-aws` connects an AWS account, and an admin then chooses AWS on the Connections page. This costs money. **It has not been tested against real AWS.** What was checked, and what not, is in [docs/aws.md](docs/aws.md).

## The API

| Kind | What it holds |
| --- | --- |
| `EnvironmentTemplate` | Title, description, category, components, sizes, allowed add-ons and limits. Admins write it |
| `Environment` | Template, lifetime, size, public URL, add-ons, and overrides per component, or whole components with a custom template. Users write it |
| `EnvironmentRecord` | The activity log of one environment. Only the controller writes it |
| `Connections` | One object, `default`: which cloud new environments use, and the state of everything Runway depends on |
| `Postgres`, `Bucket`, `Queue`, `Table`, `Topic`, `CloudAccess` | What the controller asks Crossplane for. In the environment's namespace |

The operator creates a namespace `env-<name>` with:

| Object | Purpose |
| --- | --- |
| ResourceQuota | Caps CPU, memory and pods at the chosen size |
| LimitRange | Gives each container its share, so pods fit the quota |
| NetworkPolicy | Lets in only pods of the same namespace. A second one lets the public gateway reach the entry component, if there is a public URL |
| RoleBinding | Gives the owner the built-in `edit` role in this namespace only |
| Deployment and Service | One of each per component |
| HTTPRoute | The public URL |
| Add-ons and Secrets | The requests to Crossplane, and the logins for the programs |

## How it works

```mermaid
flowchart LR
  you([You]) --> portal & cli[kubectl runway]
  portal -- as you --> api[Kubernetes API]
  cli --> api
  api --> admission[Policies and webhooks]
  api <--> operator[Runway operator]
  operator --> ns[Namespace env-name<br/>programs, limits, network rules]
  operator --> log[EnvironmentRecord<br/>the activity log]
  operator --> addon[Postgres, Bucket, Queue, Table, Topic]
  addon --> crossplane[Crossplane]
  crossplane --> db[Database in the namespace]
  crossplane --> cloud[MockCloud or AWS]
  internet([Browser]) --> gateway[Envoy Gateway] --> ns
```

### The reconcile loop

Every reconcile reads the current state and moves it one step toward the spec. It keeps nothing in memory between calls.

1. Get the Environment. Gone means done.
2. If it is being deleted: save the container logs, remove what is in it, wait until the namespace and every cloud resource are really gone, close the log, then remove the finalizer.
3. Make sure the finalizer is set and the log exists.
4. Compute `expiresAt = creationTimestamp + spec.ttl` and write it to status.
5. If now is at or past `expiresAt`: delete the Environment. Step 2 finishes the job.
6. Work out the plan, check that what it needs is there, and create or update everything.
7. Set the phase from what is really running, and add to the log what it is missing.
8. Return `RequeueAfter: expiresAt - now`.

Step 8 is only a wake-up call. If it is lost in a crash, the informer lists every Environment on restart and step 5 catches anything that expired meanwhile.

### The activity log

The log is worked out by comparing, not by remembering. An object whose UID is not in the record was created. One in the record that no longer exists was removed. A spec that differs from the last one seen is an edit. So a crash between "created" and "written down" loses nothing, and a second look adds nothing.

- Each entry has a time, who, what, why, a result and one sentence. What takes time also has a start, an end and a duration. New objects carry their settings, edits the old and the new value.
- **Values of environment variables are never in it**, only their names. Logins are never in it either.
- **Who did it** comes from the mutating webhook, which overwrites whatever a client claims. A plain `kubectl delete` does not pass there, so it is recorded as "unknown". The portal and the CLI leave a note first.
- The same entries are a JSON line in the controller's log and a Kubernetes Event.
- Before an environment goes, the last 200 lines of each component are saved for 30 days in a Secret. Only its owner and admins can read them.

What it cannot do is under [Limits](#limits).

### Add-ons

The controller writes a `Postgres`, `Bucket`, `Queue`, `Table` or `Topic`. A Crossplane Composition turns it into the real thing. Programs get everything as variables from Secrets, and a cloud user of their own that can reach only what belongs to this environment. If there is a topic and a queue, the queue gets every message of the topic.

MockCloud keeps everything in memory. If its pod restarts, the buckets are gone, Crossplane makes them again, and the log says "Repaired". What was *in* them is lost.

### Connections

| Connection | How it is checked | Needed for |
| --- | --- | --- |
| Kubernetes | The API server answers | Everything |
| Public URLs | The Gateway is programmed | `publicURL` |
| Crossplane | It is healthy and serves the add-ons | All add-ons |
| MockCloud | A real read through its provider config, and its health address | `bucket`, `queue`, `table`, `topic` |
| AWS | A real read through its provider config | `bucket`, `queue`, `table`, `topic` |
| Docker | There is no such connection. v0 had one. Runway no longer talks to Docker; Kubernetes runs the containers | |

The checks run every 20 seconds. "Connected" means that a real call worked a moment ago.

### Design decisions

- **One function decides what a request means.** `plan.Resolve` merges a template with somebody's choices. The webhook calls it to accept or refuse, the controller to build, and the portal to list what will be created. They cannot disagree.
- **Extending is a spec change, not an annotation.** To extend, raise `spec.ttl`. An "extend by 4h" annotation that the controller reads and removes would be a one-shot event hidden inside a design that is supposed to react only to current state.
- **Environments and templates are cluster-scoped.** A namespaced object cannot own a Namespace through an ownerReference. A cluster-scoped Environment can.
- **The finalizer makes deletion foreground.** Owner references alone would garbage-collect the namespace in the background. The finalizer deletes it and waits, so when `kubectl delete environment` returns the name is free and nothing is still running.
- **A namespace that already exists is never adopted.** If `env-<name>` exists and is not owned by this Environment, Runway reports `NamespaceConflict` and touches nothing. Adopting it would delete someone else's workloads at expiry.
- **The owner is the authenticated user.** The webhook sets `spec.owner` from the API server's `userInfo`, rejects any other value, and a CEL rule makes it immutable. Nobody can use up another user's limit.
- **The controller holds `bind`, not `edit`.** Kubernetes refuses to let a controller grant permissions it does not have. Instead of giving the controller `edit` everywhere, it gets the `bind` verb on the `edit` ClusterRole only.
- **Only the owner can change or delete an Environment.** A CEL policy compares the caller with `spec.owner`. The controller and cluster admins are exempt because they hold a custom `administer` verb, which the policy checks by asking the API server's authorizer. No service-account name is written into the policy, and deletion never depends on a webhook.
- **Everything owned is watched.** Delete the Service or the NetworkPolicy by hand and the next reconcile puts it back.
- **Time comes from an injected clock.** The reconciler never calls `time.Now()`, so tests step a fake clock instead of sleeping.
- **Optional parts are optional.** Without the Gateway API, Crossplane or MockCloud the manager starts and builds everything that does not need them. An environment that does need one says which. When one appears later, the manager restarts itself in order and begins to watch it.
- **One Composition for two clouds.** A bucket on MockCloud and a bucket on AWS go through the same Crossplane resources. Only the provider config differs, and the endpoint the programs get.

The reasons for smaller choices, and what was rejected, are in [docs/DECISIONS.md](docs/DECISIONS.md).

### Admission: two mechanisms, on purpose

| Rule | Where | Why there |
| --- | --- | --- |
| Name is 3-40 characters with no dots; TTL between 1m and 168h; owner and template immutable | ValidatingAdmissionPolicy (CEL), `config/admission/` | Needs only the object. Runs inside the API server: no network hop, no outage mode |
| Only the owner (or an administrator) may update or delete | ValidatingAdmissionPolicy (CEL + authorizer check) | Needs only the object and the caller. Covers DELETE without a webhook in the deletion path |
| Sizes, replicas, add-ons, component names and public URL fit the template, and all pods fit the size | Validating webhook, through `plan.Resolve` | Needs to read the template |
| Template exists; TTL fits the template (`maxTTL` on create, `maxLifetime` on extend); at most 3 Environments per owner | Validating webhook (Go) | Needs to read other objects |
| TTL and size get defaults; owner and "changed by" set from the caller | Mutating webhook (Go) | Needs the request's user |
| A template in use cannot be deleted | Validating webhook on EnvironmentTemplate | Needs to list Environments |

The webhooks use `failurePolicy: Fail`: if they are down, new Environments are refused instead of slipping through unchecked. They are registered for create and update only, and they let through any object that is already being deleted, so a webhook outage never blocks cleanup.

### The portal

```
browser -> (oauth2-proxy: GitHub login) -> portal -> Kubernetes API as that user
                                                      -> CEL policies -> webhooks -> stored
                                                      operator reconciles -> watch -> event stream -> browser
```

- **Impersonation, not privileges.** The portal's service account can do one thing: impersonate users. Every call, for pods, logs and Secrets too, is made as the signed-in person. The portal contains no authorization code.
- **No database, no rules.** The form asks the cluster with a server-side dry run while you type. What the page shows as an error is what the webhook said.
- **Live updates.** Each open page holds one event stream. It carries new log entries, and for everything else only the news that something changed. After a break one catch-up event makes the page read everything again.
- **Usernames are prefixed** (`github:alice`, `dev:alice`). Without the prefix, someone with the GitHub login `kubernetes-admin` would become the cluster admin.
- **Two sign-in modes.** `--auth=dev` (the default deploy) lets anyone pick a name, for demos. `--auth=proxy` trusts oauth2-proxy's headers; the shipped overlay runs the proxy as a sidecar and binds the portal to 127.0.0.1, so nothing else can send those headers. See [docs/github-login.md](docs/github-login.md).
- **Cross-site requests are refused.** Every state-changing request must carry a header that only the page's own script can add. A strict Content-Security-Policy allows nothing from anywhere else.
- **React at build time only.** The page in `web/` is built into the Go binary. There is no Node at run time.

### Metrics

| Metric | Meaning |
| --- | --- |
| `runway_environments{phase}` | Environments by phase, counted from the cache at scrape time |
| `runway_time_to_ready_seconds` | Histogram: creation until the workload is available |
| `runway_expiry_lag_seconds` | Histogram: how late an expiry was acted on. Near zero when healthy; grows by the length of an outage |

Reconcile errors, queue depth and latency come from controller-runtime's built-in `controller_runtime_*` metrics. Every phase change that matters (`Ready`, `TTLChanged`, `Expired`) is also a Kubernetes Event on the Environment.

## The crash demo

```sh
kubectl apply -f - <<EOF
apiVersion: runway.pranjalbareth.github.io/v1alpha1
kind: Environment
metadata: {name: crash-demo}
spec: {template: beacon, ttl: 2m}
EOF
kubectl scale deployment runway-controller-manager -n runway-system --replicas=0
sleep 180                       # the TTL runs out with nothing watching
kubectl get environment crash-demo   # still there: nobody is home
kubectl scale deployment runway-controller-manager -n runway-system --replicas=1
kubectl get environment crash-demo -w   # deleted on the first reconcile
```

## Tests

```sh
make test       # unit + envtest (a real API server and etcd, no nodes), and the page
make lint
make test-e2e   # kind: deploys the operator and runs the crash and failover tests
cd web && npm run test:browser   # a real browser against make dev-up
```

| Layer | Where | What it proves |
| --- | --- | --- |
| Plan | `internal/plan/` | Every way to merge a template and a request, and every refusal |
| Log | `internal/activity/` | Sentences, no duplicates, what is dropped when it is full, and that the largest record fits into one object |
| Reconciler | `internal/controller/` | Provisioning, idempotence, expiry, restart safety, never adopting, add-ons, connections, and that no login or variable value is ever written down. Uses a fake clock |
| Admission | `internal/webhook/v1alpha1/` | Every webhook rule and the shipped CEL policies, against a real API server, as ordinary users with only the shipped RBAC |
| Portal | `internal/portal/` | API server, controller, webhooks, policies and portal in one process. The portal runs with only its shipped ClusterRole |
| Plugin | `internal/cli/` | Commands, tables and lifetimes |
| Page | `web/src/*.test.ts` | What the form sends, and where errors go |
| Browser | `web/tests/` | Sign in, search, provision, watch, extend, customize, delete, at desktop and phone width, with an accessibility check and an empty console |
| e2e | `test/e2e/` | On kind: the TTL runs out while the controller is dead; the leader of two is killed; admission fails closed; owner boundaries |

What was run, when, and what came out is in [docs/TESTING.md](docs/TESTING.md), with what could not be tested.

## Code map

[docs/CODE-TOUR.md](docs/CODE-TOUR.md) explains each part. Read the first five in this order.

| File | Lines | What it holds |
| --- | --- | --- |
| `internal/controller/ttl.go` | 40 | The definition of expiry |
| `internal/controller/environment_controller.go` | 780 | The reconcile loop, the finalizer, status, watches |
| `internal/activity/log.go` | 540 | The activity log: what to write, by comparing |
| `internal/plan/plan.go` | 260 | What a request means |
| `internal/webhook/v1alpha1/environment_webhook.go` | 270 | Defaults, who did it, and cross-object validation |
| `config/admission/environment_policy.yaml` | 70 | The CEL rules, including ownership |
| `internal/controller/resources.go` | 220 | What each owned object looks like |
| `internal/controller/addons.go` | 610 | Requests to Crossplane, logins, and what is left in the cloud |
| `config/crossplane/compositions.yaml` | 300 | How a request becomes a database, a bucket, a queue, a table or a topic |
| `internal/controller/connections_controller.go` | 550 | The checks behind the Connections page |
| `internal/controller/capabilities.go` | 220 | Which optional APIs exist |
| `internal/controller/public.go` | 180 | The route and its network rule |
| `internal/controller/describe.go` | 180 | The settings of an object, as the log stores them |
| `internal/controller/record.go` | 330 | Reading and writing records |
| `internal/controller/environmentrecord_controller.go` | 110 | Deleting records after 30 days |
| `internal/portal/kube.go` | 170 | A client per user; API errors as sentences |
| `internal/portal/server.go` | 290 | Addresses, sign-in and errors of the portal |
| `internal/portal/stream.go` | 160 | The event stream |
| `internal/portal/detail.go` | 280 | Everything about one environment |
| `web/src/live.ts` | 120 | How the page stays up to date |
| `web/src/pages/Environment.tsx` | 230 | The page of one environment |
| `internal/cli/commands.go` | 530 | `kubectl runway` |
| `hack/dev/up.sh` | 110 | The local cluster |

Generated, or scaffolding from kubebuilder: `zz_generated.*`, `config/crd`, most of `config/default` and `config/rbac`, `dist/`, and most of the `Makefile`.

## Limits

- **The log is not an audit trail.** A request that admission refuses is not in it, and a cluster admin could edit a record. For a trail that nobody can change, use the API server's own audit log.
- **Two quick edits can become one entry**, because the log compares states.
- **The per-owner limit is not atomic.** Two creates by the same user at the same instant can both pass the count.
- **Clock skew moves expiry.** `creationTimestamp` is stamped by the API server and "now" is read by the controller.
- **Expiry needs the API server.** If it is down at `expiresAt`, deletion happens when it is back.
- **Everyone can list every Environment and read every record.** RBAC cannot filter a list by owner. So do not put secrets into environment variables. Changing or deleting someone else's is refused.
- **Dev sign-in is not authentication.** Use the GitHub overlay anywhere other people can reach the portal.
- **Egress is open.** The NetworkPolicy isolates ingress only.
- **Public URLs are plain HTTP.** The shared gateway has no certificate.
- **Postgres is throwaway.** It has no volume. If its pod restarts, the data is gone.
- **An edit can interrupt a component with one replica**, usually for less than a minute. The old pod goes before the new one starts, because an extra pod might not fit into the size. Use two replicas to avoid it.
- **A cloud resource can show up as "repaired" while it is being created.** Crossplane's AWS provider sometimes creates an access key, fails to note it down, and creates another. The log shows both. Deleting the environment removes both.
- **The Helm chart belongs in the namespace `runway-system`.** Another one also needs the manager's `--system-namespace` flag.
- **AWS is built and not tested**, see [docs/aws.md](docs/aws.md).
- **The local cluster is heavy.** After `make dev-up` on a stopped cluster, a small laptop needs up to 20 minutes until everything is calm. Until then requests can time out and connections can show as offline. It settles by itself.
- **Add-ons need memory.** Each Crossplane AWS provider is a program of about 1 GB on disk, and three of them run.
- **NetworkPolicy needs a CNI that enforces it.** kind's default CNI does in recent versions; some others do not.

## License

Apache 2.0, see [LICENSE](LICENSE).
