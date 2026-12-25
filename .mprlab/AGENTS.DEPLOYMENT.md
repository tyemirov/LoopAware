# Deployment And Native Preparation Policy

Read this guide for deployment configuration, release, publication, deployment, or native preparation.
Apply each section only when its stated condition applies. Preserve the selected product and platform contracts.

## Deployment Tool

Each repository selects its deployment tool and owns its deployment configuration.

- Find the selected tool through root `AGENTS.md`, the repository documents, and the recipes of the delivery commands.
- Before you change deployment configuration or run a delivery command, read the documents of the selected tool for its installed version.
- Those documents are the sole authority on the configuration format, commands, options, versions, stored state, evidence, and recovery of the tool.
- If a shared guide disagrees with those documents about the tool, follow the documents and report the difference.
- Correct a defect of the tool in the repository of the tool. Correct a defect of the configuration in the repository that owns it.
- Keep application-specific rules out of the tool.

**Repository additions**

### Selected Manifest Contract

Apply this section when the task changes or validates a selected application manifest.

- Keep the selected application manifest versionless.
- Keep `owner`, `release`, and `lifecycle` as the required baseline fields.
- Use the three catalogs `resources`, `artifacts`, and `targets`.
- Reject authored `publications` and `publication` references.
- Use explicit identity lists and ordered command lists.
- Declare CI and execution policy in the selected manifest's `lifecycle` field.
- Apply the current iOS baseline below and validate the selected manifest against the installed Gateway schema.
- A field added to an existing shape must be optional.
- A field added to an existing shape must have one canonical default.
- Normalize that default before manifest identity calculation.
- Add a declaration kind only with one closed shape.
- Reject unknown fields and `schema_version`.

#### Current iOS Baseline

The operator selected a fresh iOS contract on September 10, 2026.
Previous iOS adapter acceptance does not constrain this contract.

- Require `build_system: local` and a repository-relative `.mjs` path in `build.ios`.
- Build and sign iOS artifacts locally through the shared native builder.
- Publish the sealed IPA through the shared App Store Connect adapter.
- Reject iOS `.sh` adapters, Xcode Cloud requests, and cloud publication receipts.
- Do not add compatibility dispatch, obsolete aliases, or migration requirements for the removed iOS contract.
- Preserve the declared TestFlight or App Store destination and its export restriction.

This baseline does not authorize removal of stored releases, credentials, or deployment state.

### Gateway Lifecycle Execution

Apply this section when the repository uses the selected-manifest lifecycle or owns Gateway infrastructure operations.

- Use the installed `fwd` runtime for application and infrastructure operations.
- Use `make deploy` for the complete application lifecycle.
- Use `make release` for preparation or `make publish` to finish at verified publication.
- Pass the selected application Git root through `--app-root`.
- Use `FWD_EXECUTABLE` for an explicit installed command.
- Preserve application source validation, release policy, resource ownership, private inputs, and sealed receipts.
- Keep each operation and its child calls on one captured runtime package and dependency environment.
- Keep Gateway inventory and private config under `FWD_OPERATOR_ROOT`.
- Use `$HOME/.config/fwd` as the default operator root.
- Select an explicit version with `fwd install --version <version>` to change the active runtime.
- Keep installation, application operations, and operator-controlled production activation as separate gates.
- Repeat the same lifecycle command after correcting a failure. Gateway owns reconciliation and local pipeline cleanup.

### Manifest Environment Resolution

Apply this section to Gateway lifecycle operations that use a selected manifest.

- Set `environment.source` to a literal path whenever the manifest references variables. Resolve relative paths from the application Git root.
- Resolve public variable references and private input assignments exclusively from the selected file.
- Allow a literal-only manifest to omit the source. Require any explicitly selected file to be readable.
- Capture the file once during manifest admission. Keep a separate capture for each application and reuse it throughout that application's lifecycle.
- Validate the whole selected manifest before CI, builds, host contact, or provider calls. Report missing names and their manifest locations.
- Validate every selected manifest before application-set effects. Check readiness against the selected resources and their declared dependencies.
- Use the ordinary process environment for native tools and other process context. Use provider-native credential stores where the Gateway provider contract permits them.
- Keep captured private values outside command arguments, logs, public artifacts, plans, receipts, and state documents.

### Native Build Adapters

Apply this section to the iOS and Android store builds.

- Use `artifacts.mobile[]` and its declared build adapters. Invoke the shared Gateway builder through them.
- Keep each adapter limited to application request construction and exit-status propagation.
- Execute the adapters and native inputs from the selected source commit.
- Keep provider authentication, artifact checks, submission journals, and retry decisions in Gateway.

### Gateway Credential Inputs

Apply this section when Gateway credentials are necessary.

- Find credential references in the selected manifest and resolve them during manifest processing.
- When a reference has no value, examine only the selected input sources.
- Keep certificate and key artifact paths specified in the validated configuration.
- Apply the general Credential Discovery gate in `POLICY.md` before reporting a credential blocker.

### Single Manifest Authority

- Use `.mprlab/deploy/resources.yml` as the only tracked production deployment file for a deployable application.
- Run `make validate` to check that manifest with the installed Gateway.
- Keep local orchestration outside `.mprlab/deploy/` and outside production lifecycle inputs.
- Use only the environment source explicitly selected by the manifest for private file inputs.
- Preserve application source validation and the Gateway-owned lifecycle boundary.

## Delivery Commands

Use the root Make targets that the repository declares. [Application Onboarding](AGENTS.PRODUCT.md#application-onboarding) defines the standard set.

- Use `make validate` to check the deployment configuration. Run it after each configuration change and before each delivery. A passing result does not authorize or prove a delivery.
- Use `make deploy` for the complete delivery. Use `make release` or `make publish` only when the repository defines them.
- After a failure, correct the cause. Inspect uncertain external results before you repeat the same command.
- Run each delivery operation through these commands or the documented commands of the selected tool.
- Keep local orchestration separate from production delivery. A local topology can be different from the production topology.
- `make deploy` does not replace the pull-request unit-test workflow in `.mprlab/POLICY.md`. Keep that workflow in GitHub Actions.

## Operation Authority

- Require explicit user authorization for each release, publication, deployment, installation, DNS change, state or data transfer, and destructive cleanup. Authorization for one operation does not permit another.
- A request for an audit, diagnosis, or readiness check authorizes none of these operations.
- The user controls the production rollout and interactive credentials.
- Work only on the repositories that the user selects. Preserve concurrent work.
- During an audit or diagnosis, report the failed boundary, its owner, and the next action. Do not turn the diagnosis into a redesign or migration.

## Delivery Results

Report each result separately. One result does not prove another.

- Keep preparation, publication, deployment, store processing, store review, and public availability separate.
- Keep deployment success, application data readiness, and functional acceptance separate.
- Use a deployment health endpoint only for basic operational health. Keep data imports, data freshness, and user workflows outside it.
- For an HTTP service, serve that endpoint at `/healthz` with status 200 and the plain text `OK`.
- Let the application run its schema migrations and data imports. Do not make deployment wait for application data recovery.
- A plan, a source checkout, or an earlier report does not prove the installed version or the current external state.
- A mocked provider or container does not prove a real deployment.

## Static Website Hosting

Apply this section to deployment or publication work for a browser frontend.

- Use GitHub Pages as the production host for each deployable browser frontend.
- Declare the browser frontend with a `targets.github_pages.sites[]` declaration in `.mprlab/deploy/resources.yml`.
- Use `gh-pages` as the publication branch.
- The GitHub Pages repository can differ from the application repository.
- Keep API and service routes on hostnames that differ from the website hostname.
- Reserve the GitHub Pages domain and its `www` hostname for GitHub Pages.
- Treat a container as an artifact source only when its static output goes to GitHub Pages.
- Verify publication through the public website and `/.mprlab-release.json`.
- Run the Governor check after each selected manifest change and before each release, publish, or deploy operation.

## Native Preparation Authority

The operator selected this contract on October 26, 2026.

- Let CocoaPods and Gradle own dependency resolution and native metadata.
- Use ordinary `pod install` for native dependency preparation.
- Keep preparation records limited to application identity, configuration, dependency versions, toolchain versions, and completed command results.
- Do not use file hashes, fingerprints, whole-file comparisons, or lock restoration as readiness gates.
- Verify required native files and their selected application configuration.
- Permit native metadata changes that retain the required configuration.
- Keep asset and plugin freshness outside configuration verification claims.
- Preserve native command failures, signing checks, application versions, build numbers, and provider results.

## Delivery Credentials

Apply this section when a delivery needs credentials.

- Use the credential inputs that the repository and the documents of its deployment tool specify.
- Apply the Credential Discovery gate in `POLICY.md` before you report a credential blocker.
- Keep private values outside source control, public artifacts, plans, diagnostics, and logs.
- Finish independent preparation and validation before you request a sign-in. Name the provider, account, missing access, and planned action.
