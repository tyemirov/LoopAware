# Application Product Policy

Read this guide for application onboarding and changes to user-interface behavior.
Apply each section only to its named operation. These product decisions remain binding.

## Application Onboarding

These requirements apply to repositories with an owned application runtime or delivery work.
A root `up` target declares a local runtime. A root `release`, `publish`, or `deploy` target declares delivery work.
Package delivery and managed resource changes also count as delivery work.
Governance files alone do not complete application onboarding.

Each repository exposes the same root Make targets. The repository decides how each target does its work and which tools it uses.

| Target | Required for | Result |
| --- | --- | --- |
| `test` | Every application | Run the full unit suite without secrets or live services. |
| `ci` | Every application | Run the complete gate. The [mandatory full CI authority](POLICY.md) controls when it runs. |
| `validate` | Every application | Report whether the deployment configuration is valid. |
| `deploy` | Every application | Complete the delivery. |
| `release`, `publish` | Optional | Prepare the release artifacts, or make them available. |
| `up`, `down` | An owned local runtime | Start or stop the local application. |

- Read root `AGENTS.md`, this policy, and every applicable guide before the corresponding action.
- Obey their requirements throughout implementation, tests, documentation, and delivery preparation.
- Require `up` and `down` only for an owned application runtime.
- Determine runtime ownership from runnable source, native application artifacts, and Compose projects.
- A package or other delivery without a runtime needs no local start or stop command.
- Make `validate` check the complete deployment configuration with the selected deployment tool. Include release scripts that the repository owns. Exit with status 0 only for a valid configuration, and print each violation.
- Make `validate` change no file, host, provider, or stored state. It needs no network service, and it runs no build, test suite, CI, or delivery.
- Keep private values out of the `validate` output. Do not start Governor from `validate`.
- Require the pull-request unit-test workflow from `.mprlab/POLICY.md`.
- Make `up` prepare and start the current local application.
- Make `down` stop only that local application and its owned resources.
- Make an already stopped application a successful `down` result.
- Preserve user data during ordinary start and stop operations.
- Implement repository-owned deployment wiring through inline recipes or repository-owned scripts.
- For the deployment configuration, apply [Deployment Tool](AGENTS.DEPLOYMENT.md#deployment-tool).
- Keep local start and stop separate from release, publication, and deployment.
- Reject missing commands, empty targets, placeholder recipes, and deployment wiring that cannot be verified.
- Preserve command failures through each wrapper and public Make target.
- For onboarding acceptance, verify the routing of the delivery commands with a headless integration run.
- For an owned runtime, also verify start, stop and isolation.
- Inject external operation boundaries when actual operations require separate authorization.
- Keep visible applications, desktop input, and production operations outside onboarding validation.
- Run every applicable policy check and record the command and result.
- Resolve failed checks before reporting application onboarding as complete.
- Report remaining requirements as blockers, including their exact owning boundary.

The normalizer inspects Makefiles and scripts without executing them. When it can verify the Make definitions and `validate` starts no excluded work, it runs only `make validate`.
A pass does not prove the behavior of the other commands, policy compliance, or deployment success.
Application ownership requires source review beyond broad language and stack profiles.
For libraries, documentation, or tools without an application runtime or a delivery target, record the source evidence for that scope decision.
Do not create placeholder runtime commands to satisfy an inapplicable application contract.

## Automatic Data Updates And Persistence

This is a binding product principle for every user interface.

- Load current data automatically when a view opens and when its relevant data changes.
- Update stale data automatically after reconnection and when the user returns to the view.
- Never require or expose refresh or reload controls for data synchronization.
- Persist valid user edits automatically. Never require or expose save controls for data persistence.
- Show pending, saved, validation, conflict, and failure states without requiring a manual refresh or save.
- Preserve unsaved edits during background updates, request failures, and concurrent changes.
- Serialize writes and retain newer edits when an earlier write completes.
- Keep explicit controls for user intent, such as creation, deletion, activation, and confirmation of consequential actions.
- Do not use an explicit action as a substitute for automatic data persistence.
- Cover automatic updates, persistence, error recovery, and account isolation in unit tests. Write the required integration tests through the public interface.
