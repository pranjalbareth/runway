# Code tour

For each important file: what it does, what to read in which order, why it is
built that way, what breaks without it, and three questions somebody may ask.

Read the first four parts in order. The rest can be read in any order.

1. [The reconcile loop](#1-the-reconcile-loop)
2. [Expiry](#2-expiry)
3. [The finalizer](#3-the-finalizer)
4. [The activity log](#4-the-activity-log)
5. [The plan](#5-the-plan)
6. [The webhooks](#6-the-webhooks)
7. [Building the objects](#7-building-the-objects)
8. [Add-ons](#8-add-ons)
9. [Connections](#9-connections)
10. [Public URLs](#10-public-urls)
11. [The portal's server](#11-the-portals-server)
12. [The web page](#12-the-web-page)
13. [The command line](#13-the-command-line)
14. [The local cluster](#14-the-local-cluster)

## 1. The reconcile loop

[internal/controller/environment_controller.go](../internal/controller/environment_controller.go)

**What it does.** Moves one Environment a step closer to its spec. Kubernetes
calls it whenever the Environment, or anything it owns, changes.

**Read in this order.** `Reconcile` (the eight numbered steps), then
`ensureResources` (what gets built, in order), then `ensure` (create or update
one object), then `SetupWithManager` at the end (what wakes it up).

**Why this way.** It is *level-triggered*. It does not ask "what happened?" but
"what is true now, and what should be true?". So a missed event, a crash or a
second call for the same reason do no harm. Every write happens through
`ensure`, which also makes the Environment the owner of the object. Ownership
does two jobs: Kubernetes removes the object together with its owner, and a
change to the object calls `Reconcile` again. That second one is the whole of
drift repair.

**What breaks without it.** Everything. If only the ownership were missing, a
Service deleted by hand would stay missing.

**Questions**

- *What happens if the controller crashes half way through building?* The next
  call starts from the top. What exists is left as it is, what is missing is
  created.
- *Why is there no list of pending work?* The queue only holds names. What to
  do is worked out from the cluster each time, so there is nothing to lose.
- *Why does `ensure` refuse an object it did not create?* Owning it would mean
  deleting it at expiry. It could hold somebody's work. The environment reports
  `ObjectConflict` and waits.

## 2. Expiry

[internal/controller/ttl.go](../internal/controller/ttl.go)

**What it does.** `ExpiresAt` is `creationTimestamp + spec.ttl`. `Expired` and
`Remaining` compare that with the time they are given.

**Read in this order.** `ExpiresAt`, `Expired`, `Remaining`, then step 5 and
step 8 of `Reconcile`, then `expire`.

**Why this way.** The time of death can be computed from the object, so nobody
has to remember it. Step 8 asks to be called again when the time is up. That is
an alarm clock, not the source of truth: after a restart every Environment is
looked at once, and step 5 finds the ones whose time ran out meanwhile.

**What breaks without it.** With a timer in memory, a restart would forget
every deadline. That is exactly what the first Runway did with `setTimeout`.

**Questions**

- *What if the controller is down when the TTL runs out?* It is deleted as soon
  as the controller is back. The test kills the controller to prove it.
- *Why is the clock injected?* Tests move it forward by hours without waiting.
  It also means no `time.Now()` can sneak in.
- *Why does the delete carry a UID?* Between reading and deleting, somebody
  could have made a new Environment with the same name. The UID makes the API
  server refuse that delete.

## 3. The finalizer

`finalize` in
[environment_controller.go](../internal/controller/environment_controller.go)

**What it does.** A finalizer is a name on an object. Kubernetes does not
remove the object while the name is there. Runway adds it before it creates
anything and takes it off when everything is gone.

**Read in this order.** Step 3 of `Reconcile`, then `finalize`, then
`removeAddons` in [addons.go](../internal/controller/addons.go), then
`stuckOn`.

**Why this way.** The order matters: save the container logs (pods take them
along), delete the add-ons, wait until the cloud confirms, delete the
namespace, close the log, release. When `kubectl delete environment` returns,
nothing is left.

**What breaks without it.** The Environment would vanish at once and a bucket
could stay behind in AWS, costing money, with nobody left who knows about it.
For the same reason it is never released to get unstuck.

**Questions**

- *What if the cloud does not answer?* The Environment stays `Deleting`. Its
  condition and its log name the resource and the reason.
- *Why not rely on garbage collection alone?* It works inside the cluster, but
  it does not wait and it cannot tell you when it is done.
- *Why does it poll the namespace every two seconds when it is watched?* The
  watch normally wins. The poll is there in case the event is lost.

## 4. The activity log

[internal/activity/log.go](../internal/activity/log.go) compares.
[internal/controller/record.go](../internal/controller/record.go) loads and
saves. [internal/activity/edits.go](../internal/activity/edits.go) finds out
what a person changed. [internal/activity/words.go](../internal/activity/words.go)
writes the sentences.

**What it does.** Answers what Runway created, changed, repaired and deleted,
when, for whom and why. It is one `EnvironmentRecord` per Environment and
outlives it by 30 days.

**Read in this order.** `Objects` in log.go, then `created`, `recreated`,
`compared` and `removed`; then `openLog` and `saveLog` in record.go; then
`Edits`.

**Why this way.** Nothing is written from memory of what just happened. The
record keeps a list of the objects it knows, each with its UID. Each call
compares that list with the cluster:

| In the cluster | In the record | Meaning |
| --- | --- | --- |
| yes | no | created |
| yes, another UID | yes | it was gone and was made again: repaired |
| no | yes | removed |
| other settings | yes | changed |

So a crash between "created" and "written down" loses nothing: the next call
finds an object the record does not know. And calling twice adds nothing, since
the second time there is no difference left.

`saveLog` stores the record first and only then writes the Kubernetes Events
and the JSON log lines. The record is the truth, the others are copies.

**What breaks without it.** The environments still work. But nobody could say
afterwards what happened, because everything else is deleted with them.

**Questions**

- *How do you know who edited it?* The mutating webhook writes the
  authenticated user into an annotation on every change of the spec and throws
  away what the client sent. A `DELETE` never passes that webhook, so the portal
  and the CLI stamp the object just before. A plain `kubectl delete` is
  recorded as "unknown" instead of guessing.
- *How do you notice a changed variable without storing its value?* The record
  keeps a keyed fingerprint (an HMAC). A plain hash of a short value could be
  guessed.
- *Can it lose something?* Two quick edits can become one entry. A setting that
  was changed by hand and put back is only noticed while it is put back, so a
  crash in that instant loses the entry, not the repair.

## 5. The plan

[internal/plan/plan.go](../internal/plan/plan.go)

**What it does.** `Resolve(env, template)` merges what the user asked for with
what the template offers, and returns exactly what will be built, or an error
for each field that is wrong.

**Read in this order.** The `Plan` type, `Resolve`, then `Preview` in
[preview.go](../internal/plan/preview.go).

**Why this way.** The webhook calls it to say yes or no. The controller calls
it to build. There is one function, so they cannot disagree. It needs no
cluster and no clock, so its test is a table.

**What breaks without it.** The webhook would accept something the controller
cannot build, and the user would find out from a condition instead of from the
form.

**Questions**

- *What does it refuse?* Unknown components, unknown sizes, too many replicas,
  a public URL or an add-on the template does not allow, a variable an add-on
  already provides, and more pods than fit, counting the pods of add-ons.
- *Can it still fail in the controller?* Yes, if the template was edited later.
  Then nothing is changed and the condition says `InvalidPlan`.
- *Why is `Preview` here and not in the portal?* The CLI shows the same list. A
  test compares it with what was really created.

## 6. The webhooks

[internal/webhook/v1alpha1/environment_webhook.go](../internal/webhook/v1alpha1/environment_webhook.go)
and [connections_webhook.go](../internal/webhook/v1alpha1/connections_webhook.go)

**What they do.** Before the API server stores an object, the mutating webhook
fills in the owner and who changed it. The validating webhook then accepts or
refuses.

**Read in this order.** `Default`, `ValidateCreate`, `ValidateUpdate`, then
[config/admission/environment_policy.yaml](../config/admission/environment_policy.yaml).

**Why this way.** Rules that need another object (the template, or how many
environments somebody has) are in the webhook. Rules that only look at the
request itself are CEL policies that the API server runs by itself. The most
important rule, that only the owner may change or delete, is one of those, so it
holds even when Runway is down.

**What breaks without them.** People could act for others, and typing mistakes
would show up late. Nothing about deletion or expiry breaks, on purpose.

**Questions**

- *What if the webhook is down?* Creating and editing fail with a clear error.
  Deleting and expiring still work, because no webhook is asked for a delete.
- *Can a user forge `changed-by`?* No. The value from the client is always
  thrown away. A test sends a forged one.
- *Why is the limit of three environments not a CEL policy?* It has to count
  other objects, which CEL cannot do. Two requests at the same moment can slip
  past; that is written down as a limit.

## 7. Building the objects

[internal/controller/resources.go](../internal/controller/resources.go)

**What it does.** One small function per kind sets the fields Runway cares
about: `mutateNamespace`, `mutateQuota`, `mutateLimitRange`,
`mutateNetworkPolicy`, `mutateRoleBinding`, `mutateDeployment`, `mutateService`.

**Why this way.** They change only their own fields on the object as it is in
the cluster. Fields that Kubernetes fills in are left alone. Otherwise every
call would see a difference and write again, for ever.

**What breaks without it.** The network policy and the quota are what keeps one
environment from bothering another. Without them it is only a namespace.

**Questions**

- *Why a LimitRange next to the quota?* A quota refuses pods that do not say
  what they need. The LimitRange fills it in for them.
- *How does the owner get into the namespace?* A RoleBinding to the built-in
  `edit` role. The controller may *bind* `edit` but does not have it, so it
  cannot give away more than that.
- *What does the network policy allow?* Traffic from the same namespace, and
  nothing else from inside the cluster.

## 8. Add-ons

[internal/controller/addons.go](../internal/controller/addons.go) and
[config/crossplane/compositions.yaml](../config/crossplane/compositions.yaml)

**What they do.** The controller writes a small object: `Postgres`, `Bucket`,
`Queue` or `CloudAccess`. Crossplane turns it into the real thing and reports
back.

**Read in this order.** `missingConnection`, `ensureAddons`, `backendOf`,
`ensureCloud`, `readSecrets`, `removeAddons`; then the Composition `bucket`.

**Why this way.** The Compositions do not know which cloud they run on.
`spec.backend` is only the name of the provider config. What works against
MockCloud is the same path that runs against AWS. The backend is written on the
object once and the API refuses to change it, so an admin who switches the
cloud cannot orphan what exists.

**What breaks without it.** Buckets and queues. Everything else works without
Crossplane, and a test runs the manager without it.

**Questions**

- *Where do the passwords live?* Postgres: made once with `crypto/rand`, in a
  Secret in the namespace. Cloud: each environment gets an IAM user that may
  only use its own bucket and queue. The provider's own key never reaches a
  workload.
- *Why must the Postgres Service be called `postgres`?* `POSTGRES_HOST` says
  so. Crossplane would generate a name otherwise.
- *What happens when MockCloud restarts?* Its memory is empty. Crossplane
  notices that the bucket is gone and makes it again. The log says "repaired",
  because the time of creation in the cloud changed.

## 9. Connections

[internal/controller/connections_controller.go](../internal/controller/connections_controller.go)
and [capabilities.go](../internal/controller/capabilities.go)

**What they do.** One object, `default`, says what Runway depends on and
whether each of those things works right now.

**Read in this order.** `Reconcile`, one check function per connection,
`cloudNow`; then `Detect` and `CapabilityWatcher`.

**Why this way.** "Connected" has to mean that a real call just succeeded. The
controller has no cloud credentials, so it lets Crossplane read one IAM user.
Each check writes the time into the probe, which raises its generation. The
provider's answer names the generation it belongs to, so an old answer cannot
pass for a new one.

**What breaks without it.** The page could not say why a template is switched
off, and people would wait for a bucket that never comes.

**Questions**

- *What if Crossplane is installed later?* The manager notices, shuts down in
  order and Kubernetes starts it again, now with the extra watches. A restart
  is cheap because nothing is kept in memory.
- *Why not watch everything from the start?* A watch on an API that does not
  exist fails, and the manager would not start.
- *Who may switch the cloud?* Whoever RBAC lets patch `Connections`: admins.

## 10. Public URLs

[internal/controller/public.go](../internal/controller/public.go)

**What it does.** Writes one HTTPRoute that sends `<name>.runway.localhost` to
the entry component, and one more NetworkPolicy that lets the proxy in.

**Why this way.** The Gateway accepts routes only from namespaces with a label
that the controller sets. `status.externalURL` is filled in only after the
Gateway has accepted the route, so an address that is shown also works. The
second policy names one port of one component. Switching the public URL off
removes both.

**What breaks without it.** The environment still works through
`kubectl port-forward`.

**Questions**

- *Could a user add a route by hand?* Not with the `edit` role: it does not
  cover HTTPRoutes.
- *Why a second policy and not a second rule?* It can be created and removed as
  a whole, and the log shows it as one thing.
- *How do two environments not clash?* The host name contains the environment's
  name, which is unique in the cluster.

## 11. The portal's server

[internal/portal/server.go](../internal/portal/server.go),
[kube.go](../internal/portal/kube.go),
[stream.go](../internal/portal/stream.go)

**What it does.** Serves the web page and a small JSON API. Every answer is a
read of the cluster and every button a write to it, made as the signed-in user.

**Read in this order.** `Handler` in `server.go` (the list of addresses), then
`signedIn` (who is asking, and with which client), then `For` in `kube.go` (the
client that acts as a user), then `follow` in `stream.go` (live changes). The
other files, `environments.go`, `detail.go` and `activity.go`, are one short
function per address.

**Why this way.** The portal's service account may do one thing: act as a
user. So Kubernetes decides what each person sees, and a mistake in the portal
cannot show more. The names it may use have a prefix (`dev:` or `github:`), so
nobody can sign in as a cluster user. The stream sends log entries as they are
written. For everything else it only says *that* something changed, and the page
reads it again. There is no copy of the state that could be wrong.

**What breaks without it.** Only the web page. Everything still works with
`kubectl`, because the portal knows no rules and stores nothing.

**Questions**

- *How does the form know what is allowed?* It does not. It sends the request
  with a server-side dry run, and the cluster runs the same webhooks and
  policies as for a real one.
- *What stops another website from pressing the buttons?* Every change needs
  the header `X-Runway-Request`. A browser does not let another site add it.
- *What happens when a watch breaks?* All of them start again and the page gets
  a `resync` event. It then reads everything visible once more.

## 12. The web page

[web/src](../web/src)

**What it does.** Shows the catalog, the form, environments with their live
log, the activity of everybody, the archive and the connections.

**Read in this order.** `api.ts` (the shapes and the one function that asks for
them), `live.ts` (the event stream and `useLoad`), `App.tsx` (which address
shows which page), then `pages/Environment.tsx`.

**Why this way.** `useLoad` is the only way a page gets data. It reads an
address, and reads it again when the stream says that this thing changed. The
pages hold no copies, so two of them can never disagree. The router is thirty
lines, because that is all this needs. React is the only library in the page.
The build is embedded in the Go program, so there is one image and no Node at
run time.

**What breaks without it.** If `useLoad` ignored `resync`, a page left open
during a restart of the portal would show old values until it is reloaded.

**Questions**

- *Why no state library?* The state is in the cluster. What is left is what
  somebody typed into a form.
- *How does an error find its field?* The cluster names it by its path, like
  `spec.components[0].replicas`. The form knows which component it sent at which
  place (`componentError` in `words.ts`).
- *What does the Content-Security-Policy forbid?* Anything not served by the
  portal: scripts, styles, fonts, pictures and connections. An injected script
  tag would not run.

## 13. The command line

[internal/cli](../internal/cli), [cmd/kubectl-runway](../cmd/kubectl-runway)

**What it does.** The same as the portal, as `kubectl runway ...`.

**Read in this order.** `commands.go` (one function per command), then
`print.go` (the tables).

**Why this way.** It uses your own kubeconfig and your own rights. What it
shares with the portal is in one place: `plan.Preview` lists what will be
created, `Extended` adds to a lifetime, and `RequestDelete` leaves a note of
who asked before it deletes.

**What breaks without it.** Nothing. A plain `kubectl delete` works too, but the
log then says "unknown" for who did it.

**Questions**

- *Why that note before a delete?* A DELETE does not pass through a mutating
  webhook, so its user cannot be stamped. An update can. So the CLI first
  updates an annotation, and the webhook writes the real user into it.
- *Why does it not ask "are you sure"?* `kubectl delete` does not either.
  `--dry-run` shows what would happen.
- *How does `activity -f` follow?* It reads the record once a second and prints
  the entries with a higher number than the last one it printed.

## 14. The local cluster

[hack/dev/up.sh](../hack/dev/up.sh), [hack/versions.env](../hack/versions.env),
[hack/catalog](../hack/catalog)

**What it does.** `make dev-up` builds a kind cluster with everything in it.

**Read in this order.** `versions.env`, then `up.sh` from top to bottom.

**Why this way.** Every step applies the same thing again or does nothing, so
it can be run at any time, for example after a change to the code. The image's
tag is its own ID. An unchanged image therefore restarts nothing.

**What breaks without it.** You would install six things by hand, in the right
order. The provider's APIs appear only minutes after Crossplane starts, which
is why its config comes last.

**Questions**

- *Why its own kubeconfig?* So that it can never touch the cluster you are
  connected to.
- *Where do the example programs come from?* They are inside the templates, as
  arguments to public Python and nginx images. `make catalog` writes them there
  from `hack/catalog`. Nothing has to be built or pushed.
- *What does `make dev-down` refuse?* To delete the cluster while environments
  still have something on AWS. Nothing would be left that could remove it.
