# ISSUES

Entries record newly discovered requests or changes.
Resolved non-recurring issues are in [ISSUES.archive.md](ISSUES.archive.md).
The [historical tracker](../issues.md/ISSUES.archive.md) preserves earlier records.
The 2026-11-18 review restored all eight recurring maintenance entries.

## BugFixes

- [ ] [B012] (P1) Start the server when the database is not available or its schema is not current
  Goal:
  The server starts and serves requests when the database is not available, a schema migration has an error, or the schema check finds a difference.
  The mandatory service startup rule in `.mprlab/POLICY.md` requires this behavior.
  At this time, the server stops when `db.InitDB` returns an error at startup.
  Requirements:
  - Remove the server stop that follows a `db.InitDB` error at startup.
  - Apply the schema migrations and the schema check when an operation needs the database. Try again after each error.
  - Until the schema check succeeds, each database operation gives an error that names the database and the cause.
  - Operations that do not use the database continue.
  - Do the schema check in the same transaction as the schema migrations. If the schema check finds a difference, roll back the transaction.
  - Do not ignore errors. Do not use a fallback.
  Deliverables:
  - Changed server startup and database access code.
  - Unit tests for a database that is not available, a schema migration with an error, and a schema difference.
  - Changed documentation for server startup and schema migrations.
  Validation:
  - Before the change, a unit test shows that the server stops when the schema check finds a difference.
  - After the change, the server starts, and each database operation gives an error that names the database and the cause.
  - Get an independent review of the plan before you change the code.
  - Run `make ci`.

- [ ] [B013] (P2) Remove content digests from idempotency checks and cursors
  Goal:
  Pingwin does not use a hash or a digest as an identity, an idempotency key, or a compatibility check.
  The mandatory semantic identity rule in `.mprlab/POLICY.md` requires this behavior.
  Requirements:
  - Compare the semantic request fields in place of the request digest for the tenant create idempotency record. The digest is in `internal/httpapi/tenant_handler.go` and `internal/tenant/repository.go`.
  - Compare the semantic request fields in place of `NotificationRequest.Digest` for the notification idempotency record.
  - Use semantic values in place of the digest in `cursorBinding` in `internal/delivery/delivery.go`.
  - Keep the API key secret digest and the SMTP identity password HMAC. These values stay in a security boundary.
  - Examine `digestForLogging` in `cmd/server/main.go`. Replace it if a log reader uses it as an identity.
  - Change each persisted table through a schema migration.
  Deliverables:
  - Changed idempotency and cursor code, schema migrations, and tests.
  Validation:
  - Verify that only code in a security boundary makes a hash or a digest to compare values.
  - Get an independent review of the plan before you change the code.
  - Run `make ci`.

## Improvements

- [x] [I014] (P1) Serve the gRPC API through a public TLS endpoint
  Goal:
  A consumer on another network sends notifications to Pingwin over TLS. The tenant API key does not go through a public network without TLS.
  Context:
  The iRoom backend moves to Google Cloud and needs this endpoint before its launch. I117 and P021 of the iRoom repository use it.
  The public hostname `pingwin-api.mprlab.com` already has a Caddy route with an automatic certificate, but only to the HTTP API.
  Requirements:
  - Add a Caddy route that sends gRPC requests at a public hostname to the same-host `pingwin.grpc` endpoint with h2c transport. Caddy supplies the TLS certificate.
  - Serve gRPC at `pingwin-api.mprlab.com` through a handler for the path prefix `/pingwin.NotificationService/`. Keep the HTTP API at its current paths.
  - Keep the private LAN endpoint, because other applications use it.
  - Keep the tenant bearer API key as the authentication for gRPC requests.
  - Add TLS transport to the Go client in `pkg/client`. The consumer states the transport. The client does not try a second transport.
  Deliverables:
  - The changed manifest.
  - The changed client code with unit tests.
  - An integration test that sends a notification through a TLS endpoint.
  - The changed [API guide](../docs/api.md) and [deployment guide](../docs/deployment.md).
  - A Pingwin release that contains the client change, and its deployment.
  Validation:
  - Before the change, a test shows that the client cannot connect to a TLS endpoint.
  - After the change, the client sends a notification through a TLS endpoint, and a request without a valid API key gets an authentication error.
  - Run the Governor check on the manifest.

  The client and CLI tests passed. The test with Caddy sent a notification through TLS and read its status.
  The server rejected an incorrect API key. Governor accepted the manifest.

## Maintenance

- [ ] [M400R] (P2) Backlog hygiene and archive
  Goal:
  Keep the issue tracker reliable, readable, and focused on active work while preserving resolved history in the appropriate archive.

  Requirements:
  - Cadence: run weekly during active development and before each release cut.
  - Validate section names, identifier prefixes, recurrence suffixes, priority markers, dependencies, and duplicate IDs against the current `issues-md-format.md`.
  - Reconcile stale statuses, duplicate issues, broken references, obsolete instructions, and entries filed under the wrong section.
  - Move completed non-recurring history to the repository issue archive or durable documentation when the active tracker becomes noisy.
  - Keep active, blocked, planning, and recurring entries visible in `ISSUES.md`.

  Deliverables:
  - Normalized `ISSUES.md` structure and statuses.
  - Updated issue archive or docs when completed entries are removed from the active tracker.
  - A short `Last run:` note summarizing the cleanup and any follow-up issues filed.

  Validation:
  - Re-read `ISSUES.md` after edits and confirm every issue is under the right section with a unique section-aware ID.
  - Confirm recurring entries remain open and keep the `R` suffix.
  - Confirm no active, blocked, recurring, or planning work was archived.
  Validation: Last run 2026-11-18: Archived nine non-recurring entries and preserved the historical tracker. Restored all eight recurring entries.

- [ ] [M401R] (P2) Polish open issues
  Goal:
  Keep unresolved work executable by making each open issue concrete, ordered, and testable.

  Requirements:
  - Cadence: run weekly during active development and before handing a repo to automated execution.
  - Review every unresolved non-recurring issue for missing context, dependencies, repro steps, acceptance criteria, and validation expectations.
  - Make priorities concrete and ensure each open issue has actionable deliverables.
  - Merge duplicate open issues or add explicit dependency links when separate entries must remain.
  - Do not close or implement issues as part of this polish pass unless that work is separately requested.

  Deliverables:
  - Open issues with enough detail for a person or agent to execute without rediscovery.
  - New or updated dependency markers where ordering matters.
  - A short `Last run:` note listing the number of issues polished and any blockers found.

  Validation:
  - Sample the open entries after the pass and confirm each has clear next actions and validation expectations.
  - Confirm no recurring runbook was marked complete.
  - Confirm duplicates were merged or explicitly cross-referenced.
  Validation: Last run 2026-11-18: Reviewed I002, F001, and F002. Recorded the remaining source work and provider selection.

- [ ] [M402R] (P2) Architecture and policy review
  Goal:
  Catch architecture, policy, and workflow drift before it becomes hidden maintenance debt.

  Requirements:
  - Cadence: run monthly, before large refactors, and after major framework or runtime changes.
  - Review the codebase, docs, and workflow against `AGENTS.md`, `POLICY.md`, stack guides, and the current architecture notes.
  - Look for drift from forward-only contracts, edge-validation boundaries, smart-constructor usage, testing policy, and module ownership.
  - Record findings as new Maintenance issues with concrete scope, priority, and validation.
  - Close the pass with a no-action note only when the review finds no actionable drift.

  Deliverables:
  - New Maintenance issues for each actionable architecture or policy drift finding.
  - Updated notes on areas reviewed and areas intentionally left unchanged.
  - A short `Last run:` note with the review scope and outcome.

  Validation:
  - Confirm every finding is represented as an issue with owner-readable context and validation criteria.
  - Confirm no implementation changes were mixed into the review runbook unless separately requested.
  - Confirm all recurring runbooks remain open.

- [ ] [M403R] (P1) Dependency and security audit
  Goal:
  Keep third-party dependencies, runtime versions, and security-sensitive configuration within the current supported contract.

  Requirements:
  - Cadence: run weekly for active apps and before each release cut.
  - Inspect package managers, lockfiles, language toolchains, container bases, and generated clients for known vulnerabilities or stale direct dependencies.
  - Review auth, secret, CORS, CSP, SQL, network, and permission-sensitive configuration for drift from the current contract.
  - Prefer current supported dependencies; do not add compatibility shims for obsolete dependency behavior.
  - File separate Maintenance or BugFix issues for each actionable vulnerability, unsupported runtime, or security-contract gap.

  Deliverables:
  - Documented audit commands or data sources used for the pass.
  - Updated issues for each actionable dependency or security finding.
  - A short `Last run:` note with clean result or follow-up issue IDs.

  Validation:
  - Rerun the repository-native audit, lint, or dependency checks used for the pass.
  - Confirm every finding is either filed, fixed under a separate issue, or explicitly marked not applicable with evidence.
  - Confirm no secrets or private payloads were written into the tracker.

- [ ] [M404R] (P1) CI, release, and artifact health
  Goal:
  Keep the repository's validation, release, publication, and generated artifact surfaces trustworthy.

  Requirements:
  - Cadence: run before every release, publish, or deploy, and weekly for critical services.
  - Verify repository-native CI, lint, format, coverage, release, publish, Docker image, Pages, and artifact workflows still match the documented contract.
  - Check generated artifacts, release tags, published images, and Pages outputs for source-to-public drift.
  - File concrete follow-up issues for failing gates, stale artifacts, missing release prerequisites, or undocumented workflow changes.
  - Do not perform production deployment from this runbook unless the operator explicitly requests that deployment.

  Deliverables:
  - Recorded gate status and artifact surfaces inspected.
  - Follow-up issues for each reproducible CI, release, publish, or artifact drift problem.
  - A short `Last run:` note with commands run and any skipped surfaces.

  Validation:
  - Use repository-native `make` targets or documented release helpers for checks.
  - Confirm release and deployment ownership boundaries remain separate.
  - Confirm public or published artifacts match the intended source revision when that surface is inspected.

- [ ] [M405R] (P1) Code contract and static hygiene
  Goal:
  Keep source contracts explicit, current, and statically guarded against policy drift.

  Requirements:
  - Cadence: run monthly and before large refactors.
  - Scan for dead code, unused exports, duplicated literals, silent fallbacks, legacy aliases, compatibility reads, and zero-but-invalid domain states.
  - Check static analysis, coverage, schema, and contract guards that are supposed to prevent drift.
  - File focused Maintenance issues for each concrete violation instead of broad cleanup placeholders.
  - Keep the current canonical contract only; do not preserve obsolete behavior unless a product requirement explicitly says so.

  Deliverables:
  - Issue entries for each actionable static hygiene or contract violation.
  - Notes on static tools, searches, and contract guards used during the pass.
  - A short `Last run:` note with clean result or follow-up issue IDs.

  Validation:
  - Rerun the relevant static checks, contract tests, or repository searches used to identify drift.
  - Confirm every finding has a narrow follow-up issue and does not duplicate existing backlog work.
  - Confirm no implementation changes were mixed into the audit unless separately requested.

- [ ] [M406R] (P1) Production drift and health
  Goal:
  Detect when production, public, or scheduled runtime state has drifted from the intended repository contract.

  Requirements:
  - Cadence: run weekly for deployed services and after each publish or deploy.
  - Compare current source, runtime configuration, published images, public routes, scheduled jobs, and health checks for drift.
  - Inspect real operator-facing surfaces rather than assuming merged source is deployed.
  - File follow-up issues for stale images, stale Pages output, missing routes, failed monitors, invalid production config, or undocumented runtime differences.
  - Stop before production deploy or destructive operator actions unless the operator explicitly requests them.

  Deliverables:
  - Recorded source revision, public artifact, route, image, or health surfaces inspected.
  - Follow-up issues for each source-to-runtime drift finding.
  - A short `Last run:` note with evidence links or commands used.

  Validation:
  - Verify inspected production or public surfaces directly where access is available.
  - Confirm any deploy-required finding is filed with the exact publish/deploy boundary and owner.
  - Confirm no production state was changed by the audit unless explicitly requested.

- [ ] [M407R] (P2) Documentation and runbook hygiene
  Goal:
  Keep durable documentation and runbooks aligned with the current behavior users and operators actually rely on.

  Requirements:
  - Cadence: run before release cuts and after merge bursts that change user-facing or operator-facing behavior.
  - Review README, ARCHITECTURE, PRD, CHANGELOG, docs, runbooks, setup guides, and local workflow notes for stale behavior or missing new contracts.
  - Update docs when closed issues changed durable behavior, public APIs, operator workflows, release semantics, or deployment expectations.
  - Remove or rewrite stale instructions instead of preserving obsolete alternatives.
  - File separate issues for documentation gaps that require product or implementation decisions.

  Deliverables:
  - Updated documentation or filed follow-up issues for each gap.
  - A short `Last run:` note listing docs inspected and changes made.
  - Cross-references from archived issue history to durable docs when useful.

  Validation:
  - Check links, command names, paths, and public contract descriptions touched by the pass.
  - Confirm docs describe the current canonical path only.
  - Confirm issue archive and active tracker references remain consistent.
  Validation: Last run 2026-11-18: Updated README, deployment, shared UI, managed tenant, development, and changelog documentation.

## Features

- [ ] [F002] (P1) {F001} Add provider-backed tenant mailboxes
  Goal:
  Let a tenant provision user mailboxes for send and receive operations on a verified domain.
  Requirements:
  - Keep Pinguin focused on tenant email identity and delivery infrastructure.
  - Use one selected mailbox provider as the canonical storage and protocol boundary.
  - Require a verified sender domain before mailbox creation.
  - Create each mailbox for one exact address and one mailbox user.
  - Provision inbound delivery, persistent storage, and the provider access interface.
  - Provision authenticated SMTP submission for the mailbox address.
  - Keep message bodies and mailbox retention in the selected provider.
  - Do not add a Pinguin webmail client in the first release.
  - Keep mailbox users separate from shared forwarding addresses.
  - Keep notification delivery independent from mailbox delivery.
  - Store provider identifiers and credentials under the current tenant encryption and secret-response rules.
  - Define one-time activation and credential recovery without logging raw credentials.
  - Remove each provider mailbox during permanent tenant deletion.
  - Reject unsupported provider capabilities at the API boundary.
  Deliverables:
  - Select the canonical mailbox provider before implementation.
  - Define the canonical mailbox domain types, persistence schema, HTTP routes, and browser workflow.
  - Implement one mailbox provider adapter and its tenant-scoped lifecycle operations.
  - Add provider sandbox or local protocol integration tests for provisioning, sending, receiving, isolation, failure, and deletion.
  - Define quota, retention, abuse, bounce, and provider-outage operational rules.
  - Update `README.md` and `ARCHITECTURE.md` with the mailbox contract and scope boundary.
  - Add live provider qualification steps after local validation passes.
  Validation:
  - Verify that an unverified domain cannot create a mailbox.
  - Verify that one tenant can create, use, and delete one mailbox through public API entry points.
  - Verify that inbound mail reaches persistent mailbox storage.
  - Verify that a mailbox user can send mail through authenticated submission.
  - Verify tenant isolation and mailbox authorization.
  - Verify that provider failures return contextual errors and create no partial mailbox state.
  - Verify that secrets do not appear in API responses or logs.
  - Verify that shared forwarding and notification delivery remain unchanged.
  - Run `make ci`.

## Planning
