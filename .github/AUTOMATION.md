# GitHub Automation

GitHub Actions runs the full unit suite with `make test` for every pull request and every push to `master`.
The [unit test workflow](workflows/unit-tests.yml) is the only workflow. A contract test in `tests/config` rejects other workflow files.

An authorized `make deploy` runs the full `make ci` gate before publication and deployment.
The installed Gateway owns artifact preparation, publication, runtime convergence, and required checks.
The [deployment guide](../docs/deployment.md) defines the production prerequisites.
