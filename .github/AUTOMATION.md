# GitHub Automation

GitHub Actions runs the full unit suite with `make test` for every pull request and every push to `master`.
The [unit test workflow](workflows/unit-tests.yml) is the only workflow. A contract test in `tests/config` rejects other workflow files.
Run `make ci` locally for the final validation gate.
Run `make deploy` for the complete production pipeline.
The installed Gateway owns artifact preparation, publication, runtime convergence, and required checks.
The [deployment guide](../docs/deployment.md) defines the production prerequisites.
