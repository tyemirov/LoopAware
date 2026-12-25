# AGENTS.DOCKER.md

## Scope

Docker and container guidance for this repository. Use this guide only when Dockerfiles, Compose files, or container images are present.

## Rules

- Containers run as `root` unless the repo has a current explicit requirement otherwise.
- Prefer multi-stage Dockerfiles.
- Copy only necessary runtime artifacts into final images.
- Keep environment configuration centralized in documented env files or deployment configuration.
- Do not bake secrets into images.
- Development images must exercise current unmerged source when used for validation.
- Production images must document their base image and publish path.
- For Go builds in Docker, set `CGO_ENABLED=0` unless CGO is necessary and documented.

## Orchestration Boundaries

- Treat local orchestration and production orchestration as different contracts.
- MPR Lab has no current plan to put these contracts together.
- For production, apply the Deployment Tool section in `.mprlab/AGENTS.DEPLOYMENT.md`.
- Keep local Compose files, configuration, scripts, `make up`, `make down`, and local tests during a production contract change.
- A local topology can be different from the production topology.
- Keep local orchestration files separate from the production deployment configuration. Do not use them as production inputs.
- Apply [Static Website Hosting](AGENTS.DEPLOYMENT.md#static-website-hosting) when you select hostnames for public routes.

## Validation

- Apply the test pyramid in `.mprlab/POLICY.md`.
- Write the required integration tests for service code that runs behind a container boundary. Use build and structural checks for Dockerfile and Compose edits.
- Use `.mprlab/POLICY.md` for validation.
- During the change, run the smallest container target that validates the changed contract.
- Build the image locally when Dockerfile changes affect runtime behavior.
- Select a service or container smoke test when the task needs runtime evidence.
- Confirm exposed ports, health checks, volumes, and env variables match the documented deployment contract.
