# Repository Policy Sections

## Selected Manifest Contract

Use the FWD delivery contract. Preserve existing provider data, the deployment owner and state v1.

- Keep the selected application manifest versionless.
- Keep `owner`, `release`, and `lifecycle` as the required baseline fields.
- Select existing provider resources in `resources`, build inputs in `artifacts` and delivery results in `targets`.
- Use the FWD offline converter to review a change from the former publication catalog. Verify each binding before the change.
- Use explicit identity lists and ordered command lists.
- Declare CI and execution policy in the selected manifest's `lifecycle` field.
- Reject obsolete root collection shapes, unknown fields, and `schema_version`.

## Static Website Hosting

Apply this section to deployment or publication work for a browser frontend.

- Use GitHub Pages as the production host for each deployable browser frontend.
- Bind the browser bundle to `targets.github_pages.sites[].snapshot` in `.mprlab/deploy/resources.yml`.
- Use `gh-pages` as the publication branch.
- The GitHub Pages repository can differ from the application repository.
- Keep API and service routes on hostnames that differ from the website hostname.
- Reserve the GitHub Pages domain and its `www` hostname for GitHub Pages.
- Treat a container as an artifact source only when its static output goes to GitHub Pages.
- Verify publication through the public website and `/.mprlab-release.json`.
- Run the Governor check after each selected manifest change and before each release, publish, or deploy operation.

## Database Access

See the mandatory database requirements above.

- Use GORM for all database access. Use only GORM APIs that every GORM driver supports.
- Keep all code that is specific to the database engine in the GORM driver package `internal/db/driver`.
- Do not name a database engine or use its special behavior in other code, tests, or documentation.
- Import a GORM driver and use `gorm.Open` only in `internal/db/driver`. Tests open each database through `internal/db/dbtest`.
- To change the database engine, change only `internal/db/driver`.
- Do not depend on schema rollback in a transaction, index name scope, engine tables, or special database locations.
- List the engine module path prefixes in `internal/db/driver/engine_modules.txt`.
- The contract test in `tests/config` enforces this boundary.

## Repository Guide Requirements

These guides retain repository-specific product or operational contracts.
Preserve those contracts during shared-governance updates. Apply current agent procedures from the core policy.

- Read and retain `.mprlab/AGENTS.DOCKER.md` for its task-specific scope.

## Repository CI Requirements

Full CI, such as `make ci`, runs only inside a delivery command that the user authorizes, normally `make deploy`, or when the user names it in the current request. Use focused checks for all other work.
GitHub Actions runs the full unit suite with `make test` for every pull request and every push to `master` through `.github/workflows/unit-tests.yml`. Keep this workflow. It is routine unit validation and does not replace the `make ci` gate.
For documentation and governance guidance changes, run the applicable document and Governor checks and review changed prose.
