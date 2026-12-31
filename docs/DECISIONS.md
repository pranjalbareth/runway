# Decisions

Choices made while building Phase 3 that the spec left open. Each says what
was chosen, why, and what was rejected.

## Templates and plans

**Template components may set `command` and `args`.**
The catalog templates must do something visible using small public images. A
stock image that only takes environment variables cannot run a small program.
Rejected: publishing our own demo images (nothing may be pushed to a registry).

**A custom environment is a template too.**
`custom: true` lets an environment list whole components, and they replace the
template's. Sizes, limits, add-ons, admission and the preview then work without
a second path, and an admin who does not want it deletes one object. Rejected:
an Environment without a template, because every limit lives in the template,
and a separate kind, which would need all the same rules again. The image of a
component could already be replaced before, so this lets nobody run more.

**Rolling updates use `maxSurge: 0, maxUnavailable: 1`.**
A size can be exactly full. The Kubernetes default starts an extra pod first,
the quota refuses it, and the rollout hangs. The cost is a short gap when a
one-replica component changes. Rejected: reserving a spare pod in every size,
which makes "pods: 4" mean 3.

**An environment that no longer fits an edited template keeps running.**
The Ready condition says `InvalidPlan` and nothing is changed or removed. Its
lifetime can still be extended. Rejected: tearing it down because an admin
edited a template.

**A user may not set a variable that an add-on provides.**
One of the two values would silently win. The request is refused with the name
of the add-on.

**Objects inside the namespace are never adopted either.**
The owner has `edit` there and can create a Service with a name Runway needs.
Runway reports `ObjectConflict`, leaves it alone and looks again every 30s.

**A component that disappears from the template is removed.**
Its Deployment and Service are found by label and owner, not remembered.

## Activity log

**Everything of a record is in `spec`; there is no status.**
Only the controller writes it, and one object without a status subresource
means one atomic write per step. Rejected: data in `status`, which needs a
second write after create and leaves a moment with an empty record.

**The record keeps a list of the objects it knows, with their UIDs.**
That list is what the cluster is compared with. Entries alone would have to be
replayed to answer "is this object known?", and old entries may be dropped.

**Values of environment variables are kept as keyed fingerprints.**
Finding out that a variable changed needs something to compare with, and the
record is public. A plain hash of a short value can be guessed. The HMAC key is
in a Secret only the owner and admins can read. If the key is lost, the next
comparison starts afresh instead of reporting every variable as changed.

**Saved container logs live in the same private Secret, in `runway-system`.**
The environment's namespace is being deleted, so they cannot stay there. The
owner gets a Role that names exactly this Secret. Only the newest pod of each
component is saved.

**`changed-by` moves only when the spec changes.**
The webhook always discards what the client sent. But if alice edits and bob
then adds a label before Runway looks, the edit is still alice's. Stamping
every update would blame bob.

**A delete request counts for one minute.**
The portal and CLI stamp the object, then delete it. If the delete fails and
somebody else deletes the object an hour later, the old stamp must not name the
wrong person, so it is ignored and the log says "unknown".

**The webhook asks the API server for the controller's own name.**
It needs to tell the controller's writes from a person's. Rejected: writing the
service account's name into a flag or manifest, which breaks when renamed.

**When a log is full of entries that may not be dropped, edits are merged.**
Repairs go first, then Ready, Failed and Changed. The rest may fill 240 of the
300 places, which takes hundreds of edits; from then on an edit joins the same
person's previous one. The other 60 are for the ending, which is always written.

**A setting changed by hand and put back is noticed in passing.**
Every other entry comes from comparing the cluster with the record. This one
cannot, because once repaired there is nothing left to compare. A crash in that
instant loses that one entry. The repair itself still happens.

## Command line

**`activity -f` asks once a second.**
A record is one small object, and polling works through every proxy. Rejected:
a watch, which needs reconnect handling for a gain of less than a second.

**What will be created is one list, `plan.Preview`.**
The CLI and the portal both show it. A test compares it with what the
controller really made, so it cannot go stale.

## Connections, public URLs and add-ons

**Optional APIs are used as unstructured objects.**
Runway touches a few fields of the Gateway API, Crossplane and its AWS
provider. Importing their Go types would add three large modules. The price is
field names in strings, which the tests cover.

**When an optional API appears, the manager restarts itself.**
Watches are chosen at startup. Every 15s each replica asks which APIs exist;
when the answer changed twice in a row it shuts down in order and Kubernetes
starts it again. Rejected: adding and removing watches in a running manager.
Adding works, removing does not, and a restart costs nothing because Runway
keeps nothing in memory.

**A cloud is checked by reading one IAM user through Crossplane.**
The controller has no cloud credentials. An observe-only `User` in
`runway-system` makes the provider do the read. Every 20s Runway writes the
time into a field of it that observing ignores. That raises the object's
generation, and the provider's condition says which generation it answers, so an
old answer is never mistaken for a new one. No answer within 40s is `Offline`.
Rejected: trusting the condition alone, which stays `True` while nobody looks.

**If something is missing, nothing is built.**
An environment that needs a missing connection says so and waits. Half an
environment helps nobody.

**One environment uses one cloud.**
The first of its cloud add-ons decides, and later ones follow. The API refuses
to change `backend`, `cloudName` and `region` of an add-on that exists.

**Another internal kind, `CloudAccess`.**
The IAM user belongs to the environment, not to its bucket or its queue. With a
separate object it is made once, whichever of them are there.

**A table always has the keys `pk` and `sk`.**
Two text keys hold any data model, and an item with a time in `expires` removes
itself. Rejected: letting people choose keys, which cannot be changed later and
would make the add-on a form of its own.

**A topic delivers to the queue next to it.**
That is the reason to have both. The controller copies the queue's address to
the `Topic` once it exists, and the Secret with the topic's address comes after
the subscription, so no program publishes before somebody listens.

**DynamoDB and SNS, but not every service MockCloud has.**
Each AWS service is a provider of its own that takes about 470 MB of memory, and
these two make room for most of what people ask for. Lambda, EventBridge,
Secrets Manager, Step Functions and SES would need one more each.

**The programs start after their add-ons' Secrets exist.**
They could not start without them, and the log would fill up with failures that
mean nothing. A hash of the credentials on the pod template restarts them when
a key changes.

**The user's policy is a managed policy with an attachment.**
The provider has no namespaced resource for inline user policies. The
attachment is not listed in the log; it is part of the policy.

**What Crossplane made is known by its UID and its creation time in the cloud.**
A lost bucket is made again under the same Kubernetes object, so the UID alone
would hide the repair.

**An owner may read the route and the add-ons, not change them.**
A small ClusterRole is aggregated into the built-in `view`. Changes go through
the Environment, where they are checked and recorded.

**Every new object is only "ready" when all its pods are.**
Kubernetes calls a Deployment available when at most one pod is missing during
a rollout. With one replica that is true for a program that crashes at once.
This was seen on the cluster: the log said "Ready" and the page was down. So
Runway also counts available pods, and a pod counts after five seconds.

If the template allows a public URL, its entry component must also accept
connections on its port. On the real cluster a page answered 503 for ten
seconds after "Everything is up", because the program was still starting. Other
components are not asked: a worker often has nothing that listens.

**What Crossplane calls ready is checked again.**
Crossplane leaves a resource "ready" while the cloud does not answer. Runway
treats a cloud resource with an error as not ready.

## Portal

**The API sends Kubernetes objects as they are.**
The page then shows the names people also see in `kubectl`, and there is no
second model to keep in step. Rejected: view types for everything. The few that
exist (pods, quota, events) cut large objects down.

**The stream says what changed, not what it looks like.**
Only log entries are sent whole, because they must appear one by one. Rejected:
sending every object, which needs merge rules in the browser.

**A dry run that finds a mistake is a success.**
The question was "would you accept this?", and it was answered. With an error
status every keystroke in the form would put an error in the browser's console.

**One page to look at a template and to use it.**
Before, a click led to a description, a second one to an empty form. Now the
form is filled in, with a free name, and one click creates it. The public URL
is on if the template allows it and the cluster can give one, because the next
thing everybody does is open it.

**No router, state or component library.**
The page has nine addresses and no state of its own. `react` and `react-dom` are
the only packages in the build.

**The browser tests need a real cluster.**
They cover what unit tests cannot: that entries arrive while something is really
being built. They use the installed Chrome, so nothing is downloaded.

**On a local cluster, whoever signs in as `admin` may switch the cloud.**
The demo sign-in has no password, so this name gets that one right and no other.

## Catalog

**The examples carry their programs inside the template.**
A few kilobytes of Python or nginx configuration as arguments to a public
image. Rejected: images of our own, which would need a registry or a build
on every machine.

**The examples sign their AWS calls by hand.**
Installing boto3 at start takes long and needs the internet. The 40 lines in
`hack/catalog/cloud.py` also show that only the injected variables are used. A
real program should use an SDK.

## Local cluster

**The provider family's own program is off on a laptop.**
Each AWS provider is a 1 GB program. This one only protects provider configs
from being deleted while in use. `make cloud-aws` turns it on, because with
real AWS that protection matters.

**The image store moves to a loop device when the disk reads far ahead.**
WSL2 reads 8 MB around every page fault. Programs of 1 GB then never fit
into memory, and the first cluster read 350 MB/s and got nothing done. The
setting belongs to the whole virtual machine, so it is left alone. The loop
device lives and dies with the kind node. See `hack/dev/slow-disk.sh`.

**Only the AWS resource types in use are switched on.**
A `ManagedResourceActivationPolicy` names ten. The provider brings hundreds.

**Postgres runs without a volume.**
The data is throwaway by design. If the pod restarts the database is empty.

## A new probe for every cloud check

**What.** To check a cloud, the controller creates an observe-only IAM user
object, reads the provider's answer once and deletes the object. After a
failure the object stays until the provider succeeds.

**Why.** The first version kept one object and compared the generation in the
provider's answer. On the real cluster the provider stopped writing that
generation after an outage, and MockCloud stayed "offline" for ever.

**Rejected.** The annotation `crossplane.io/reconcile-requested-at`. Provider
v2.11.0 has the status field for it, but did not fill it in when I tried.

## Finishing the AWS provider's cleanup

**What.** The controller removes the finalizer of a `ProviderConfigUsage` when
that object is already being deleted and the cloud resource it belongs to no
longer exists.

**Why.** Provider v2.11.0 sometimes forgets this step. On the real cluster an
expired environment stayed in "Deleting" because of one such object, although
its bucket was gone. The rule "never drop the finalizer to get unstuck" is
about resources that may still cost money. Here the provider has already
confirmed that the resource is gone.

**Rejected.** Doing it after a fixed waiting time: that proves nothing.

## Crossplane counts as running without its package helper

**What.** The Crossplane check ignores the Deployment `crossplane-rbac-manager`.

**Why.** It only grants rights while a package is being installed. On a slow
disk it lost its leader election and restarted, and for that minute every
template with an add-on was switched off, although all add-ons worked.

**Rejected.** Waiting some minutes before saying "offline". That would also
hide real outages.

## Saved logs come from the newest pod that has started

**What.** When an environment is deleted, Runway reads the log of the newest
started pod of each component.

**Why.** The browser test deleted an environment one second after adding a
replica. The newest pod had no log yet, and the one that had was ignored.

**Rejected.** Saving the logs of every pod. The spec asks for one per
component, and the size limit is easier to keep.
