# Pull request texts

`gh` was not signed in on this machine, so the two pull requests could not be
opened. Both branches are pushed unless the last section says otherwise. Open
each one as a **draft**.

## Runway: `phase-3` into `main`

**Title:** Phase 3: service catalog, activity log, connections, add-ons and a new portal

### What was built

- **Templates with several components**, sizes, tags and add-ons. One pure
  function, `plan.Resolve`, decides what a request means. The webhook and the
  controller both use it.
- **The activity log.** An `EnvironmentRecord` per environment says what was
  created, changed, repaired and deleted, when, for whom and why. It is worked
  out by comparing, so a crash loses nothing and a repeat adds nothing. It is
  kept for 30 days, with the last container logs for the owner.
- **Public URLs** through the Gateway API and Envoy Gateway.
- **Add-ons** through Crossplane: Postgres in the cluster, S3 buckets and SQS
  queues on MockCloud or AWS with the same Compositions. Every environment gets
  an IAM user of its own.
- **Connections**, checked by a real call, with the choice of the cloud.
- **A React portal** built into the Go binary: catalog, provision, live
  activity, archive and connections. It still may do nothing but impersonate.
- **More commands** for `kubectl runway`, `make dev-up`, six catalog templates,
  the Helm chart, a code tour and the missing `LICENSE`.

### What was tested, and how

Everything is in `docs/TESTING.md` with its output.

- Unit and envtest tests: coverage between 86% and 98.6% in the four packages
  that have a target. Lint has no findings.
- `make test-e2e`: 10 of 10, with the crash and the leader failover test.
- A real browser on the real cluster: 6 of 6, at desktop and phone width.
- By hand on `runway-dev`: outage and restart of MockCloud, expiry while the
  controller is off, drift, isolation, and that nothing is left behind.
- A cluster without Crossplane and Gateway API, installed with the Helm chart.
- MockCloud's own suite: 327 tests.

### What was not tested

- Nothing ran against real AWS. What was proved: the resources for `aws` and
  `mockcloud` differ only in the provider config and the region.
- Sign-in through GitHub, the changed GitHub Actions workflows, and clusters
  other than kind.

### Known limits

- The log is not an audit trail: refused requests are not in it, and a cluster
  admin could edit it.
- An edit interrupts a component with one replica for up to a minute.
- Two quick edits can become one entry.
- Postgres has no volume.
- The local cluster is heavy. On a small laptop it needs up to 20 minutes after
  a restart, and it needs many gigabytes of disk.

### Read these first

1. `internal/controller/environment_controller.go`
2. `internal/activity/log.go`
3. `internal/plan/plan.go`
4. `internal/controller/addons.go`
5. `config/crossplane/compositions.yaml`

`docs/CODE-TOUR.md` explains them in order, and `docs/DECISIONS.md` says what
was chosen where the spec left it open.

## MockCloud: `crossplane-support` into `main`

**Title:** Answer what Crossplane's AWS provider asks about S3, SQS and IAM

Crossplane's AWS provider reads many more APIs than a normal program. This
fills the gaps it met:

- SQS: queue tags, and queue URLs that start with `MOCKCLOUD_PUBLIC_URL`
  instead of a fixed `http://localhost:4566`.
- IAM: answers with the result element clients expect for user policies, access
  keys, user tags and groups, and answers for `ListVirtualMFADevices` and
  `DeleteLoginProfile`, which deleting a user needs.
- S3: what real S3 returns when encryption, lifecycle, replication, logging or
  object lock is not configured.

Each has a test in the existing suite. The whole suite passes: 327 tests in 34
files. Runway pins commit `88a5569`, so please merge without squashing, or
update `MOCKCLOUD_COMMIT` in Runway's `hack/versions.env`.
