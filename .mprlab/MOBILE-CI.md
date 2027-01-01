# Mobile validation

## GitHub Actions

The `Unit tests` workflow runs `make test` for every pull request and each push to `master`.
The required `test` job runs the Go suite, the mobile API boundary tests and the app flow tests.
It uses Node.js 24 and the mobile lockfile for the npm cache.
The job requires no private credentials, native build tools or live services.

Run `make github-workflow-check` to verify the triggers, action pins, permissions,
unit command and failure handling. This check uses `uv` to load the YAML parser.

## Local checks

Run `make test-mobile-unit` for the mobile unit suite.
Use `make mobile-check` to include configuration validation, the image size audit and type checks.
Use `make mobile-adapter-check` for the installed Gateway and generated Gradle signing checks.
These checks use synthetic inputs. The signing fixture stops before bundle compilation.

For the adapter checks, supply the `fwd` command from the environment, Java 21 and
Google [bundletool 1.18.3](https://github.com/google/bundletool/releases/tag/1.18.3).
The checked-in Gradle wrapper supplies Gradle.

`make deployment-npm-visibility-check` tests the [npm publication policy](../docs/npm-publication.md#deployment-policy-checks).
It uses the installed Gateway and `uv` with Python 3.13, Ansible Core 2.19.8 and pytest 9.0.2.

## First failure

The [full CI policy](POLICY.md#confident-programming) reserves the complete gate and integration suite
for authorized delivery. The [deployment manifest](../docs/deployment.md#gateway-execution) currently disables the CI stage.
The Make gate retains the static, backend, mobile and integration groups.
It rejects parallel stages and keep-going options. Go and Node retain their native test concurrency.

Static checks exercise the Node adapter and Go monitor with controlled failures.
The Go monitor reads native JSON events and closes its own process group.
Mobile checks exercise pytest before the npm visibility tests.
Integration checks verify browser cleanup and the Playwright failure limit before the browser tests.
Each fixture checks the original diagnostic and completes its own cleanup.
