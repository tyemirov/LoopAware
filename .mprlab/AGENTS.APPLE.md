# Apple Applications

## Scope

Use this guide for iOS and macOS application release builds and distribution.
Obey root `AGENTS.md` and `.mprlab/POLICY.md`.

## Canonical iOS Flow

Build iOS release artifacts locally on a Mac.
Use `app-store-connect` as the only iOS export method.
Sign and verify each IPA, then publish that exact file to App Store Connect.
Use this flow for both TestFlight and App Store destinations.

Do not use development, ad hoc, or enterprise exports for iOS deployment.
Do not use Xcode Cloud for iOS release builds.
Use the same method for each application repository and each authorized team member.

- Preserve the declared TestFlight or App Store destination and its export restriction.
- Keep an upload without review separate from an App Review submission. For a review of an update, supply localized release notes. Require separate authorization to replace a submission.
- Reject cloud builds as input for iOS publication.
- Remove obsolete iOS cloud build scripts and disable their release workflows.
- Preserve stored releases, credentials, and deployment state.
- Keep simulator builds and development separate from release acceptance.
- Require the declared Xcode toolchain and repository dependencies on the build Mac.
- Keep the build independent of a personal cache, personal signing identity, or registered test device.
- Require explicit authorization for each public store release.

## macOS Distribution

Choose exactly one build method for each macOS artifact. A failed build stops that operation.
Keep store builds and direct notarized downloads separate.

- For a local store build, record the Xcode version, project or workspace, scheme, export intent, team, signing identities and provisioning profiles that the build uses. Keep private values outside source control.
- Use a temporary keychain for application and installer signing. Remove it and extracted private files on exit.
- An Xcode Cloud store build can submit to App Store Connect. Disclose that submission before the build. At publication, verify the exact run and processed build without another upload.
- For an Xcode Cloud store build, use the `APP_STORE_ELIGIBLE` or `INTERNAL_ONLY` distribution audience. Use Developer ID signing only for direct notarized distribution.
- For a direct download, publish the notarized archive.
- Preserve the provider build identity, signing result and distribution evidence for each channel.

## Ownership

The repository selects the tools that build and publish each artifact. The documents of those tools specify how to configure them.
Each application owns its identifiers, native project, shared scheme, dependencies, version policy, and selected private inputs.

- Keep identifiers and build inputs in source-controlled application files.
- Build from the selected application source.
- Document each private input in the repository. Keep its value outside source control.

## iOS Signing Inputs

A certificate alone cannot sign an application.
A signing identity contains the certificate and its corresponding private key.
A PKCS#12 file can carry that identity between Macs.
The repository's private inputs must supply that file, its password, and the required App Store Connect API credentials.
An ignored environment file does not arrive with a Git clone.

- Declare how authorized team members receive the private inputs before release acceptance.
- Keep private keys, passwords, and secret values outside source control and build output.
- Require the same team signing identity on each build Mac.
- Use a temporary keychain that the build creates and unlocks with its own generated password.
- Import the declared signing identity and permit the required Apple signing tools to use it without a prompt.
- Delete the temporary keychain and extracted private files when the build ends.
- Use App Store Connect API authentication for provisioning profile access and store publication.
- Select the provisioning profile for the declared application and distribution method.
- Do not require registered devices for App Store or TestFlight distribution.
- Stop before the build when a required private input is absent or invalid.
- Do not request account login or personal keychain passwords during a release.

## iOS Project And Dependency Inputs

- Commit the Xcode project or workspace, shared scheme, dependency declarations, and lockfiles.
- Declare the required Xcode version and other build tools in the repository.
- Install the declared dependencies during the build.
- For Expo applications, generate native projects before release and commit the governed output.
- Record application identity, configuration, dependency versions, toolchain versions, and native command results.
- Verify required native files and their selected application configuration before a release build.
- Use ordinary `pod install`.
- Keep Expo CLI and EAS outside release, publication, and deployment.
- When precompiled libraries are required, stop if those libraries are unavailable.

## Build And Distribution Evidence

- For iOS, allocate the version and build number through the repository's release policy.
- For macOS, retain the build number and identity of the selected local or cloud build.
- For iOS, record the application identifier, toolchain, version, build number, and native build result.
- For macOS, record the selected version, build method, distribution result and artifact identity.
- For cloud builds, retain the workflow and exact provider build identifier through processing and retry.
- Require the signed application to match the declared identifier, version, and build number.
- Publish only the exact signed artifact or verified cloud build to its declared destination.
- After an interruption, verify provider state before another submission.
- Reuse completed artifacts after the native identity, version, and signing checks pass.
- Reject conflicting source, artifact, or provider state.
- Keep store processing, review, public availability, and device acceptance as separate results.

## Validation

Use `.mprlab/POLICY.md` for unit tests and final validation. Write the required integration tests for changed native boundaries.
Controlled native tools prove the shared command contract.
A successful local build with actual Apple signing inputs proves native signing for that application.
A verified store record proves submission of the selected artifact.
Use simulators, emulators, and automated browsers for device acceptance.

## Apple References

- [Unattended code signing](https://developer.apple.com/forums/thread/712005)
- [App Store provisioning profiles](https://developer.apple.com/help/account/provisioning-profiles/create-an-app-store-provisioning-profile/)
- [Build and distribution automation](https://developer.apple.com/videos/play/wwdc2021/10204/)
- [Build uploads](https://developer.apple.com/help/app-store-connect/manage-builds/upload-builds/)
