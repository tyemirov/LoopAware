// @ts-check
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { appendFileSync, createReadStream, mkdirSync, mkdtempSync, realpathSync } from 'node:fs';
import { isAbsolute, join, resolve } from 'node:path';

const platform = 'linux-amd64';
const repository = resolve(import.meta.dirname, '..');
const required = (name) => {
  const value = process.env[name];
  assert.ok(value, `Hosted Mobile checks require ${name}.`);
  return value;
};
assert.ok(process.env.GH_TOKEN, 'Hosted Mobile checks require the MPRLAB_GATEWAY_READ_TOKEN Actions secret.');
const runner = realpathSync(required('RUNNER_TEMP'));
const environmentFile = required('GITHUB_ENV');
assert.ok(isAbsolute(environmentFile), 'GITHUB_ENV must be an absolute path.');

/** @param {string} executable @param {string[]} args @param {boolean} capture */
function run(executable, args, capture = false) {
  const result = spawnSync(executable, args, {
    cwd: repository, env: { ...process.env, CI: '1' }, encoding: 'utf8',
    stdio: ['ignore', capture ? 'pipe' : 'inherit', 'inherit'],
  });
  if (result.error) throw result.error;
  if (result.status !== 0) process.exit(result.status ?? 1);
  return result.stdout;
}
const python = JSON.parse(run('python3', ['-c', 'import json,sys,venv; print(json.dumps({"executable":sys.executable,"version":list(sys.version_info[:2])}))'], true));
assert.ok(python.version[0] === 3 && python.version[1] >= 12 && python.version[1] < 15, 'Gateway installation requires Python 3.12 through 3.14.');
assert.ok(isAbsolute(python.executable), 'Select an absolute Python executable.');
const work = mkdtempSync(join(runner, 'loopaware-mobile-gateway-'));
const download = join(work, 'download'), seed = join(work, 'seed'), application = join(work, 'application');
for (const directory of [download, seed, application]) mkdirSync(directory);
const release = JSON.parse(run('gh', ['api', 'repos/MarcoPoloResearchLab/fwd/releases/latest'], true));
const tag = release.tag_name;
const asset = release.assets.find((/** @type {{name: string}} */ entry) => entry.name === `fwd-${tag}-${platform}.tar.gz`);
assert.ok(asset, `The latest fwd release must contain a ${platform} archive.`);
assert.match(String(asset.digest), /^sha256:[0-9a-f]{64}$/, 'Missing or invalid fwd release digest.');
run('gh', ['release', 'download', tag, '--repo', 'MarcoPoloResearchLab/fwd', '--pattern', asset.name, '--dir', download]);
const archive = join(download, asset.name);
const digest = createHash('sha256');
for await (const chunk of createReadStream(archive)) digest.update(chunk);
assert.equal('sha256:' + digest.digest('hex'), asset.digest, 'The archive digest must match the published fwd asset.');
run('tar', ['-xzf', archive, '-C', seed]);
run(process.execPath, [join(repository, 'tests/mobile/android-signing-context.mjs'), '--write-installation-fixture', application]);
const commands = join(work, 'commands');
run(join(seed, 'bin/fwd'), ['install', '--version', tag, '--repo-root', application,
  '--archive', archive, '--install-root', join(work, 'installation'), '--bin-root', commands,
  '--cache-root', join(work, 'cache'), '--python', python.executable]);
const executable = join(commands, 'fwd');
run(executable, ['version', '--json']);
appendFileSync(environmentFile, `FWD_EXECUTABLE=${executable}\n`);
console.log('Hosted Mobile checks use the installed fwd.');
