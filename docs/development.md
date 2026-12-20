# Development

## Toolchain

The Go module requires Go 1.25.4 or later.
The backend accesses its database only through GORM.
The browser uses ES modules, Alpine.js, and `mpr-ui`.
The repository uses its Makefile for local automation.

Install the locked browser dependencies and Playwright browsers:

```bash
npm ci
npx playwright install --with-deps
```

Node.js and npm are required for these commands.
Build the server with `make build`.
The output is `bin/pingwin`.
The CLI and doctor build commands are in the [API](api.md) and [configuration](configuration.md) guides.

## Validation targets

| Target | Scope |
| --- | --- |
| `make check-format` | Verify Go formatting. |
| `make format` | Format Go source files. |
| `make lint` | Analyze Go code and tests with go vet, staticcheck, and ineffassign. |
| `make test` or `make test-unit` | Run the in-process Go suite with controlled dependencies. |
| `make test-coverage` | Run the unit suite and require 100% Go statement coverage. |
| `make test-integration` | Run the separately selected CLI, service, database contention, and Gateway integration checks. |
| `make test-image` | Build the production image and verify the server, doctor, and current executable set. |
| `make test-frontend` | Run the Playwright browser suite. |
| `make test-shared-ui` | Run focused shared-library candidate scenarios. |
| `make test-delivery` | Run focused delivery-history Go, HTTP, configuration, and startup scenarios. |
| `make test-delivery-contract` | Check affected GORM, environment, and production declaration contracts. |
| `make test-delivery-coverage` | Collect focused delivery-history coverage through `COVERAGE_PROFILE`. |
| `make test-delivery-frontend` | Run delivery-history and affected navigation browser scenarios. |
| `make ci` | Run Go format checks, analysis, and the unit coverage gate. |

GitHub Actions runs `make test` for every pull request and every push to `master`.
See [GitHub automation](../.github/AUTOMATION.md).

The unit suite uses in-process protocol peers, HTTP recorders, and isolated database fixtures.
Tests open each database through [`internal/db/dbtest`](../internal/db/dbtest/).
A contract test in `tests/config` rejects engine module imports, GORM driver imports, and `gorm.Open` uses outside the GORM driver.
The GORM driver lists its engine module path prefixes in [`internal/db/driver/engine_modules.txt`](../internal/db/driver/engine_modules.txt).
Put Go integration cases in files with the `integration` build tag and use the `TestIntegration` prefix for their test functions.
Select those checks when a change needs evidence from real component interactions.

Browser tests cover authentication, tenant lifecycle, responsive layout, Event log, SMTP relay, accessibility, and visual snapshots.
The harness starts a local server with the managed tenant API and TAuth test boundary.
Google responses are controlled inputs.
Browser acceptance does not establish live Google sign-in or provider delivery.
The [shared UI migration](mpr-ui-migration.md) explains pinned candidate qualification and hosted activation.

The reusable notification worker comes from `github.com/tyemirov/utils/scheduler`.
Its repository and dispatcher interfaces permit reuse in other binaries.
The [delivery guide](smtp_delivery_plan.md) describes the Pingwin adapter and protocol tests.

## Schema migrations

Server startup applies schema migrations before any listener opens.
[`gormigrate`](https://github.com/go-gormigrate/gormigrate) runs the registered list in [`internal/db/schema_migrations.go`](../internal/db/schema_migrations.go) inside one GORM transaction.
The `schema_migrations` table records the ID of each applied migration, so a migration runs once per database.
After the migrations, startup validates every table, column, and index against the current models.
A failed migration or validation stops startup, and the failed migration is not recorded.

New and existing databases use the same migration list.
The first migration, `202612100000_baseline_v1_2_0`, creates the frozen v1.2.0 schema from [`internal/db/baseline_schema.go`](../internal/db/baseline_schema.go) in an empty database.
In a database without migration history, it validates that the tables match that baseline exactly and records it.

When a change adds, removes, or renames a persisted field or index:

1. Change the model.
2. Append a migration to `schemaMigrations()` with an ID in the `YYYYMMDDHHMM_description` format.
3. Inside the migration, declare frozen local structs with `TableName()` methods. Do not use the current model types.
4. Change the schema through `transaction.Migrator()`, for example `AddColumn`, `CreateIndex`, `RenameColumn`, or `DropColumn`.
5. Change data through structured GORM queries on the frozen structs. Do not write SQL.
6. Add a unit test that seeds rows in the pre-migration shape and applies the migration. Check the rows and the new schema.

Use the `transaction` argument for every statement in a migration.
Use only GORM APIs, so a migration works with every GORM driver.
Only the GORM driver in [`internal/db/driver`](../internal/db/driver/) knows the database engine.

Never change, reorder, or remove a migration that a release contains.
Migrations have no rollback functions. Fix a defective migration with a new migration.

`make test` fails when a model changes without a migration.
The unit fixtures build every database through the migrations and then validate it against the current models.
`TestSchemaMigrationsBuildTheCurrentModelSchema` also compares column types, nullability, defaults, indexes, and foreign keys with a schema built directly from the models.

When every deployment has recorded a migration, a maintainer can move the baseline to that migration.
Replace the baseline structs with the schema at that point, give the baseline a new ID, and remove the earlier migrations.

## Issue maintenance

The [active tracker](../.mprlab/ISSUES.md) contains current work and recurring maintenance.
The [resolved archive](../.mprlab/ISSUES.archive.md) preserves complete issue entries.
The [historical snapshot](../issues.md/ISSUES.archive.md) preserves earlier identifiers and contracts.
Review completed issues for documentation changes before moving them to the archive.
Update the document that owns each changed product, architecture, operator, or testing contract.
Keep production operations in the relevant runbook and use code validation for implementation closure.

## Visual baselines

Snapshots use one host-independent path, locale `en-US`, and timezone `America/Los_Angeles`.
For an accepted visual change, refresh Pingwin-owned baselines:

```bash
make test-frontend-update
```

Then run the normal browser suite:

```bash
make test-frontend
```

## Protobuf generation

Edit the canonical [`pkg/proto/pingwin.proto`](../pkg/proto/pingwin.proto) definition for gRPC contract changes.
Install `protoc` and the Go protobuf generators for regeneration.
Then run:

```bash
make generate-proto
```

Go clients import packages from the `github.com/tyemirov/pingwin` module.
The RPC namespace is `pingwin.NotificationService`.

Install the client from the [released Pingwin source](api.md#go-client). Select the release tag explicitly.

Run the authenticated TLS test with the recording email provider.

```bash
make test-integration INTEGRATION_PACKAGES=./cmd/server GO_TEST_FLAGS="-run ^TestIntegrationNotificationClientTLS -count=1"
```

The test verifies rejection of an untrusted certificate, an incorrect host name and an invalid tenant key. It then sends and reads back a notification.

## Browser implementation

The [architecture document](../ARCHITECTURE.md#browser-structure) assigns modules and shared-shell responsibilities.
The component references are [`web/js/core/README.md`](../web/js/core/README.md) and [`web/js/ui/README.md`](../web/js/ui/README.md).
