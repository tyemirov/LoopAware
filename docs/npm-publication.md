# npm Publication Credentials

## Canonical Input

The `react-native-client` resource declares `@loopaware/react-native` at `https://registry.npmjs.org/`.
Set `NPM_API_KEY` in the ignored `.mprlab/deploy/.env` file selected by `environment.source`.
Gateway captures this assignment during manifest admission and supplies it to npm through standard input.
Keep the token outside tracked files and command arguments.

## Loading And Authentication

Gateway validates the selected credential locally before it calls npm.
The registry confirms write access when it accepts publication of an absent version. Gateway checks the exact version and tag. If the version was absent at the initial read, Gateway also compares the registry archive with the sealed archive.
If npm reports an authentication or permission error, check the selected token's publication access to `@loopaware/react-native` and its expiration.
See [npm access tokens](https://docs.npmjs.com/about-access-tokens/) and
[token creation](https://docs.npmjs.com/creating-and-viewing-access-tokens/).

After correcting a failure, repeat the selected command from the [deployment runbook](deployment.md). Gateway reconciles the provider results.

## npm Version Verification

npm can accept an archive with HTTP 202 before its version becomes available to `npm view`.
During this interval, the version read can return `E404`.

LoopAware declares a separate policy for `app_publish.npm.version_verify` in `.mprlab/deploy/resources.yml`.
Its finite `attempt_limit: 1443` permits about four hours of observation with the declared intervals.
Gateway rejects `attempt_limit: 0` at the lifecycle manifest boundary.

Gateway continues until the version becomes available or the attempt limit ends.
The intervals remain 2, 5, and then 10 seconds between attempts.
Terminal errors, including `E401` and `E403`, stop the operation immediately.

With immediate responses, the last attempt occurs at 14,407 seconds.
Slower responses extend the observation.

## npm Archive Visibility

The `app_publish.npm.archive_read` operation checks the exact package archive after the version and tag checks.
It uses the version-check intervals and `attempt_limit: 1443`.
Terminal authentication and permission errors stop immediately.
Gateway retries `ETARGET` for this archive read. The initial version read and upload have their own attempt limits.

## Deployment policy checks

Run `make deployment-npm-visibility-check` with `uv` and the `fwd` command that the environment supplies. [Mobile CI](../.mprlab/MOBILE-CI.md) describes the hosted installation.
The suite runs the installed release plan on a synthetic checkout with a local Git origin. It verifies manifest admission and the selected environment file.
The npm cases use the installed retry planner with simulated time and registry responses.
The fixture represents delayed version and archive reads as pending observations for the
Gateway polling action. It sends transport and authorization errors directly to the action.
The checks verify the package, registry, observation times, terminal errors and attempt limits.

The FWD Go publisher classifies the registry responses. When qualifying that behavior,
run the matching FWD release's `TestPublicationNPM` cases for delayed reads, denied access,
conflicting results and recovery. The LoopAware policy checks use synthetic inputs throughout.
