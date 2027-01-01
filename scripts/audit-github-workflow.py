# /// script
# requires-python = ">=3.11"
# dependencies = ["PyYAML==6.0.3"]
# ///
"""Check the GitHub unit job and the separate, complete Make gate."""
from pathlib import Path
import re
import sys
from typing import Any

import yaml

REPOSITORY = Path(__file__).resolve().parent.parent
WORKFLOWS = REPOSITORY / ".github/workflows"
UNIT_WORKFLOW = WORKFLOWS / "unit-tests.yml"
UNIT_CHECK = "test"
ACTION_INPUTS = {
    "actions/checkout": {},
    "actions/setup-go": {"go-version-file": "go.mod", "check-latest": "true", "cache": "true"},
    "actions/setup-node": {
        "node-version": "24",
        "cache": "npm",
        "cache-dependency-path": "mobile/package-lock.json",
    },
}


def require(condition: bool, message: str) -> None:
    if not condition:
        raise ValueError(message)


class WorkflowLoader(yaml.BaseLoader):
    """Keep GitHub's 'on' key literal and reject ambiguous mappings."""

    def construct_mapping(self, node: yaml.MappingNode, deep: bool = False) -> dict[str, Any]:
        mapping = super().construct_mapping(node, deep=deep)
        require(len(mapping) == len(node.value), f"duplicate key near line {node.start_mark.line + 1}")
        return mapping


def check_workflow() -> None:
    files = {path for path in WORKFLOWS.iterdir() if path.suffix.lower() in {".yml", ".yaml"}}
    require(files == {UNIT_WORKFLOW} and not UNIT_WORKFLOW.is_symlink(), "expected only unit-tests.yml")
    source = UNIT_WORKFLOW.read_text(encoding="utf-8")
    workflow = yaml.load(source, Loader=WorkflowLoader)
    require(isinstance(workflow, dict) and set(workflow) == {
        "name", "on", "concurrency", "permissions", "env", "jobs",
    }, "unexpected workflow fields")
    require(workflow["on"] == {"push": {"branches": ["master"]}, "pull_request": ""},
            "run on every pull request and every push to master without filters")
    require(workflow["permissions"] == {"contents": "read"}, "grant only read access to contents")
    require(workflow["env"] == {
        "GOCACHE": "${{ github.workspace }}/.cache/go-build",
        "NPM_CONFIG_CACHE": "${{ github.workspace }}/.cache/npm",
    }, "the unit job needs only the Go and npm cache paths")
    require(workflow["concurrency"] == {"group": "unit-tests-${{ github.ref }}", "cancel-in-progress": "true"},
            "keep concurrent unit runs isolated by ref")
    jobs = workflow["jobs"]
    require(isinstance(jobs, dict) and set(jobs) == {"unit-tests"}, "expected one unit job")
    job = jobs["unit-tests"]
    require(isinstance(job, dict) and set(job) == {"name", "runs-on", "steps"}
            and job["name"] == UNIT_CHECK and job["runs-on"] == "ubuntu-latest",
            "the required test job must run unconditionally and propagate failures")
    steps = job["steps"]
    require(isinstance(steps, list) and len(steps) == len(ACTION_INPUTS) + 1
            and all(isinstance(step, dict) for step in steps), "expected three setup actions and one test step")
    for action, step in zip(ACTION_INPUTS, steps[:-1], strict=True):
        reference = step.get("uses")
        require(isinstance(reference, str) and re.fullmatch(re.escape(action) + r"@[0-9a-f]{40}", reference) is not None,
                f"expected {action} pinned to an immutable commit")
        require(set(step) <= {"name", "uses", "with"} and step.get("with", {}) == ACTION_INPUTS[action],
                f"unexpected setup or conditional execution for {action}")
    require(set(steps[-1]) <= {"name", "run"} and steps[-1].get("run") == "make test",
            "the final step must run only make test and propagate failure")


def check_makefile() -> None:
    source = (REPOSITORY / "Makefile").read_text(encoding="utf-8")
    # Every target in a literal Make rule inherits that rule's prerequisites.
    # Collect every declaration, including the common CI failure policy.
    requirements: dict[str, list[str]] = {}
    recipes: dict[str, list[str]] = {}
    targets: list[str] = []
    for line in re.sub(r"\\\n[ \t]*", " ", source).splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        if line.startswith("\t"):
            for target in targets:
                recipes[target].append(line.strip())
            continue
        names, separator, dependencies = line.partition(":")
        targets = names.split() if separator and not dependencies.startswith("=") else []
        for target in targets:
            requirements.setdefault(target, []).append(dependencies.strip())
            recipes.setdefault(target, [])

    for target, expected in {
        "test": ["test-unit test-mobile-unit"],
        "test-unit": ["", "go run ./tools/testmonitor -- ./..."],
        "test-mobile-unit": [
            "mobile-install",
            "$(MOBILE_NPM_COMMAND) --prefix $(MOBILE_DIR) run test:api-boundaries",
            "$(MAKE) --no-print-directory mobile-app-flow-check",
        ],
        "mobile-install": ["", "$(MOBILE_NPM_COMMAND) --prefix $(MOBILE_DIR) ci"],
        "mobile-app-flow-check": ["", "$(MOBILE_NPM_COMMAND) --prefix $(MOBILE_DIR) run test:app-flow"],
        "mobile-adapter-check": [
            "",
            "node tests/mobile/ios-release.mjs",
            'JAVA_HOME="$(JAVA_HOME)" node tests/mobile/android-signing.mjs',
        ],
        "test-integration-all": ["", "LOOPAWARE_TEST_SUITE=test:all ./tests/scripts/run-integration.sh"],
    }.items():
        require(requirements.get(target) == expected[:1] and recipes.get(target) == expected[1:],
                f"unexpected prerequisites or commands for {target}")

    for target, prerequisites in {
        "ci": "ci-checks ci-backend ci-mobile ci-integration",
        "ci-checks": "first-failure-node-check first-failure-go-check tidy-check config-audit security-audit build lint",
        "ci-backend": "test-unit test-race",
        "ci-mobile": "mobile-release-check deployment-npm-visibility-check",
        "ci-integration": "first-failure-browser-check test-resource-theme test-integration-runner test-integration-all",
    }.items():
        require(requirements.get(target) == ["ci-stage-policy", prerequisites],
                f"unexpected prerequisites for {target}")
    require(requirements.get("deployment-npm-visibility-check") == ["first-failure-pytest-check"],
            "retain the pytest failure check")
    require(any("mobile-adapter-check" in rule.split() for rule in requirements.get("mobile-release-check", [])),
            "retain both local mobile adapter checks")
    require(requirements.get("first-failure-browser-check") == ["tests-browser-install"],
            "retain browser installation before the browser failure check")


def check_dependabot() -> None:
    source = (REPOSITORY / ".github/dependabot.yml").read_text(encoding="utf-8")
    updates = yaml.load(source, Loader=WorkflowLoader)["updates"]
    expected = {("gomod", "/"), ("docker", "/"), ("github-actions", "/"),
                ("npm", "/tests"), ("npm", "/clients/react-native"), ("npm", "/mobile")}
    require(len(updates) == len(expected)
            and {(update["package-ecosystem"], update["directory"]) for update in updates} == expected,
            "Dependabot must cover all six shipped dependency roots")


try:
    check_workflow()
    check_makefile()
    check_dependabot()
except (OSError, ValueError, KeyError, TypeError, yaml.YAMLError) as error:
    print(f"github_workflow_audit_failed: {error}", file=sys.stderr)
    raise SystemExit(1) from error
