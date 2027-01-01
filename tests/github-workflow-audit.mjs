// @ts-check
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
const repository = resolve(import.meta.dirname, '..');
const original = readFileSync(join(repository, '.github/workflows/unit-tests.yml'), 'utf8');
const originalMake = readFileSync(join(repository, 'Makefile'), 'utf8');
const fixture = mkdtempSync(join(tmpdir(), 'loopaware-workflow-audit-'));
/** @type {Array<[string, (source: string) => string, boolean, ((source: string) => string)?]>} */
const scenarios = [
  ['unit workflow with required status', source => source, true],
  ['hosted installer in local checks', source => source, false, source => source.replace('mobile-adapter-check:', 'mobile-adapter-check: hosted-setup')],
  ['missing mobile adapter coverage', source => source, false, source => source.replace('mobile-prepared-tracking-check mobile-adapter-check mobile-native-check', 'mobile-prepared-tracking-check mobile-native-check')],
  ['missing iOS release fixture', source => source, false, source => source.replace('node tests/mobile/ios-release.mjs', '')],
  ['missing Android signing fixture', source => source, false, source => source.replace('node tests/mobile/android-signing.mjs', '')],
  ['missing native Node first-failure path', source => source, false, source => source.replace('ci-checks: first-failure-node-check first-failure-go-check ', 'ci-checks: first-failure-go-check ')],
  ['missing Go first-failure path', source => source, false, source => source.replace('ci-checks: first-failure-node-check first-failure-go-check ', 'ci-checks: first-failure-node-check ')],
  ['missing pytest first-failure path', source => source, false, source => source.replace('deployment-npm-visibility-check: first-failure-pytest-check', 'deployment-npm-visibility-check:')],
  ['missing browser first-failure path', source => source, false, source => source.replace('ci-integration: first-failure-browser-check ', 'ci-integration: ')],
  ['missing shared browser prerequisite', source => source, false, source => source.replace('first-failure-browser-check: tests-browser-install', 'first-failure-browser-check:')],
  ['full CI in unit target', source => source, false, source => source.replace('test: test-unit test-mobile-unit', 'test: test-unit test-mobile-unit ci')],
  ['shared prerequisite adds CI', source => source, false, source => source + '\ntest test-unit: ci\n'],
  ['shared recipe with spaced colon', source => source, false, source => source + '\nother test    : test-integration\n'],
  ['shared prerequisite after continuation', source => source, false, source => source + '\nother \\\n  test: ci\n'],
  ['missing shared failure policy', source => source, false, source => source.replace('ci ci-checks ci-backend ci-mobile ci-integration: ci-stage-policy', 'ci ci-checks ci-mobile ci-integration: ci-stage-policy')],
  ['full CI in an indirect recipe', source => source, false, source => source.replace('go run ./tools/testmonitor -- ./...\n', 'go run ./tools/testmonitor -- ./...\n\t$(MAKE) ci\n')],
  ['integration after blank line', source => source, false, source => source.replace('test: test-unit test-mobile-unit\n', 'test: test-unit test-mobile-unit\n\n\t$(MAKE) test-integration\n')],
  ['ignored mobile failure', source => source, false, source => source.replace('run test:app-flow\n', 'run test:app-flow || true\n')],
  ['missing mobile unit suite', source => source, false, source => source.replace('test: test-unit test-mobile-unit', 'test: test-unit')],
  ['incomplete delivery gate', source => source, false, source => source.replace('ci: ci-checks ci-backend ci-mobile ci-integration', 'ci: ci-checks ci-backend ci-mobile')],
  ['missing complete integration suite', source => source, false, source => source.replace('test-integration-runner test-integration-all\n', 'test-integration-runner\n')],
  ['narrowed delivery suite', source => source, false, source => source.replace('LOOPAWARE_TEST_SUITE=test:all ', 'LOOPAWARE_TEST_SUITE=test:api ')],
  ['missing visibility checks', source => source, false, source => source.replace('mobile-release-check deployment-npm-visibility-check', 'mobile-release-check')],
  ['muted unit failure', source => source.replace('run: make test', 'run: make test || true'), false],
  ['skipped unit job', source => source.replace('    runs-on:', '    if: false\n    runs-on:'), false],
  ['conditional unit step', source => source.replace('        run:', '        if: false\n        run:'), false],
  ['continued step error', source => source.replace('        run:', '        continue-on-error: true\n        run:'), false],
  ['continued job error', source => source.replace('    runs-on:', '    continue-on-error: true\n    runs-on:'), false],
  ['duplicate run key', source => source.replace('run: make test', 'run: make ci\n        run: make test'), false],
  ['full CI instead of units', source => source.replace('run: make test', 'run: make ci'), false],
  ['additional integration invocation', source => source + '\n      - run: make test-integration\n', false],
  ['indirect matrix target', source => source.replace('run: make test', 'run: make ${{ matrix.target }}'), false],
  ['extra job', source => source + '\n  more:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make deploy\n', false],
  ['different required check', source => source.replace('    name: test\n', '    name: Tests\n'), false],
  ['wrong push branch', source => source.replace('      - master', '      - feature'), false],
  ['filtered push', source => source.replace('      - master', '      - master\n    paths: [mobile/**]'), false],
  ['filtered pull request', source => source.replace('  pull_request:', '  pull_request:\n    branches: [master]'), false],
  ['filtered PR activity', source => source.replace('  pull_request:', '  pull_request:\n    types: [opened]'), false],
  ['missing event', source => source.replace('  pull_request:', '  # pull_request:'), false],
  ['secret exposed', source => source.replace('env:\n', 'env:\n  GH_TOKEN: ${{ secrets.GH_TOKEN }}\n'), false],
  ['extra permission', source => source.replace('  contents: read', '  contents: read\n  packages: read'), false],
  ['write permission', source => source.replace('  contents: read', '  contents: write'), false],
  ['job permissions', source => source.replace('    runs-on:', '    permissions: write-all\n    runs-on:'), false],
  ['missing lockfile cache', source => source.replace('mobile/package-lock.json', 'tests/package-lock.json'), false],
  ['extra approved action', source => source.replace('      - name: Set up Go', '      - uses: actions/checkout@' + '1'.repeat(40) + '\n      - name: Set up Go'), false],
  ['wrong approved action counts', source => source.replace('actions/setup-go@', 'actions/checkout@'), false],
  ['unapproved pinned action', source => source.replace('actions/setup-node@', 'unknown/setup-node@'), false],
  ['mutable action reference', source => source.replace(/actions\/setup-go@[0-9a-f]+/, 'actions/setup-go@v7'), false],
];
try {
  for (const [name, alter, accepted, alterMake = source => source] of scenarios) {
    const root = join(fixture, name.replaceAll(' ', '-'));
    for (const relative of ['scripts/audit-github-workflow.py', '.github/dependabot.yml', 'Makefile']) {
      const destination = join(root, relative); mkdirSync(dirname(destination), { recursive: true });
      copyFileSync(join(repository, relative), destination);
    }
    const source = alter(original);
    const selectedMake = alterMake(originalMake);
    if (!accepted) assert.ok(source !== original || selectedMake !== originalMake, name);
    writeFileSync(join(root, 'Makefile'), selectedMake);
    mkdirSync(join(root, '.github/workflows'));
    writeFileSync(join(root, '.github/workflows/unit-tests.yml'), source);
    const result = spawnSync('uv', ['run', '--script', 'scripts/audit-github-workflow.py'], {
      cwd: root, stdio: ['ignore', 'pipe', 'pipe'], encoding: 'utf8',
    });
    if (accepted) {
      assert.equal(result.status, 0, result.stdout + result.stderr);
      for (const extra of ['ci.yml', 'other.yaml']) {
        const extraPath = join(root, '.github/workflows', extra);
        writeFileSync(extraPath, source.replace('run: make test', 'run: make ci'));
        const additional = spawnSync('uv', ['run', '--script', 'scripts/audit-github-workflow.py'], { cwd: root, encoding: 'utf8' });
        assert.equal(additional.status, 1, extra);
        assert.match(additional.stderr, /github_workflow_audit_failed:/);
        rmSync(extraPath);
      }
    }
    else { assert.equal(result.status, 1, name); assert.match(result.stderr, /github_workflow_audit_failed:/); }
    console.log(`Public workflow audit passed: ${name}.`);
  }
} finally { rmSync(fixture, { recursive: true, force: true }); }
