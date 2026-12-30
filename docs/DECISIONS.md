# Decisions

Choices made while building Phase 3 that the spec left open. Each says what
was chosen, why, and what was rejected.

## Templates and plans

**Template components may set `command` and `args`.**
The catalog templates must do something visible using small public images. A
stock image that only takes environment variables cannot run a small program.
Rejected: publishing our own demo images (nothing may be pushed to a registry).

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
