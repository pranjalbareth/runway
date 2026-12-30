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
