// @ts-check
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
const repository = resolve(import.meta.dirname, '../..');
const fixture = mkdtempSync(join(tmpdir(), 'loopaware-ci-runtime-test-'));
const tool = String.raw`#!NODE_EXECUTABLE
const fs=require('node:fs'),path=require('node:path');
const role=path.basename(process.argv[1]),args=process.argv.slice(2);
const value=flag=>args[args.indexOf(flag)+1];
const trace=row=>fs.appendFileSync(process.env.PUBLIC_SETUP_TRACE,JSON.stringify(row)+'\n');
if(role==='python3'){
 console.log(JSON.stringify({executable:process.argv[1],version:process.env.PUBLIC_SETUP_CASE==='old-python'?[3,11]:[3,13]}));
}else if(role==='gh'){
 trace({role,args,tokenPresent:!!process.env.GH_TOKEN});
 if(args[0]==='api'){
  const digest=require('node:crypto').createHash('sha256').update('synthetic runtime archive').digest('hex');
  if(process.env.PUBLIC_SETUP_CASE!=='missing-digest')console.log('sha256:'+(process.env.PUBLIC_SETUP_CASE==='digest-mismatch'?'0'.repeat(64):digest));
  process.exit(0);
 }
 if(process.env.PUBLIC_SETUP_CASE==='download-failure')process.exit(23);
 fs.writeFileSync(path.join(value('--dir'),value('--pattern')),'synthetic runtime archive');
}else if(role==='tar'){
 trace({role,args});
 const executable=path.join(value('-C'),'bin/fwd');
 fs.mkdirSync(path.dirname(executable),{recursive:true});fs.copyFileSync(process.execPath,executable);fs.writeFileSync(executable,fs.readFileSync(process.argv[1]));
}else if(args[0]==='install'){
 trace({role:'installer',args});
 if(process.env.PUBLIC_SETUP_CASE==='install-failure')process.exit(17);
 const app=value('--repo-root');
 const selected=JSON.parse(fs.readFileSync(path.join(app,'.mprlab/deploy/resources.yml'))).mprlab_resources;
 if(!Array.isArray(selected.environment.private_inputs)||selected.artifacts.mobile.length!==1||selected.owner!=='loopaware'||!fs.readFileSync(path.join(app,selected.environment.source),'utf8').includes('synthetic-runtime-installation-input'))process.exit(96);
 const executable=path.join(value('--install-root'),'releases/v1.2.3/linux-amd64/runtime/bin/fwd');
 fs.mkdirSync(path.dirname(executable),{recursive:true});fs.copyFileSync(process.execPath,executable);fs.writeFileSync(executable,fs.readFileSync(process.argv[1]));
}else if(args[0]==='version'){
 console.log(JSON.stringify({version:process.env.PUBLIC_SETUP_CASE==='wrong-version'?'v0.0.0':'v1.2.3',platform:'linux-amd64',lifecycle_contract:process.env.PUBLIC_SETUP_CASE==='wrong-contract'?3:4}));
}else process.exit(95);
`.replace('NODE_EXECUTABLE', process.execPath);
try {
  for (const scenario of ['success', 'missing-token', 'missing-version', 'invalid-version', 'old-python', 'download-failure', 'missing-digest', 'digest-mismatch', 'install-failure', 'wrong-version', 'wrong-contract']) {
    const root = join(fixture, scenario), tools = join(root, 'tools'), runner = join(root, 'runner');
    mkdirSync(tools, { recursive: true }); mkdirSync(runner);
    for (const name of ['gh', 'tar', 'python3']) {
      const selected = join(tools, name); copyFileSync(process.execPath, selected); writeFileSync(selected, tool);
    }
    const jobEnvironment = join(root, 'job-environment'), trace = join(root, 'trace.jsonl');
    writeFileSync(jobEnvironment, 'EXISTING_JOB_VALUE=preserved\n');
    const env = { ...process.env, PATH: `${tools}:${process.env.PATH}`, RUNNER_TEMP: runner,
      FWD_VERSION: "v1.2.3", GITHUB_ENV: jobEnvironment, PUBLIC_SETUP_TRACE: trace, PUBLIC_SETUP_CASE: scenario,
      GITHUB_TOKEN: 'ambient-token-must-not-be-used' };
    if (scenario === "missing-version") delete env.FWD_VERSION;
    if (scenario === "invalid-version") env.FWD_VERSION = "../bad";
    delete env.GH_TOKEN;
    if (scenario !== 'missing-token') env.GH_TOKEN = 'synthetic-gateway-read-token';
    const result = spawnSync('make', ['--no-print-directory', 'mobile-ci-gateway'], {
      cwd: repository, env, stdio: ['ignore', 'pipe', 'pipe'], encoding: 'utf8', maxBuffer: 1024 * 1024,
    });
    const output = result.stdout + result.stderr;
    const recorded = existsSync(trace) ? readFileSync(trace, 'utf8').trim().split('\n').map(line => JSON.parse(line)) : [];
    const exported = readFileSync(jobEnvironment, 'utf8');
    assert.ok(exported.startsWith('EXISTING_JOB_VALUE=preserved\n'));
    assert.ok(!output.includes('synthetic-gateway-read-token'));
    assert.ok(!exported.includes('synthetic-gateway-read-token'));
    assert.ok(!JSON.stringify(recorded).includes('synthetic-gateway-read-token'));
    if (scenario === 'success') {
      assert.deepEqual(recorded.map(row => row.role), ['gh', 'gh', 'tar', 'installer']);
      assert.deepEqual(recorded[0].args.slice(0, 6), ['release', 'download', 'v1.2.3', '--repo', 'MarcoPoloResearchLab/fwd', '--pattern']);
      assert.equal(recorded[0].args[6], 'fwd-v1.2.3-linux-amd64.tar.gz');
      assert.equal(result.status, 0, output);
      assert.equal(recorded[0].tokenPresent, true);
      assert.deepEqual(recorded[1].args, ['api', 'repos/MarcoPoloResearchLab/fwd/releases/tags/v1.2.3', '--jq',
        '.assets[] | select(.name == "fwd-v1.2.3-linux-amd64.tar.gz") | .digest']);
      const install = recorded[3].args;
      assert.equal(install[0], 'install');
      for (const name of ['--version', '--repo-root', '--archive', '--install-root', '--bin-root', '--cache-root', '--python']) assert.ok(install.includes(name), name);
      assert.equal(install[install.indexOf('--version') + 1], 'v1.2.3');
      assert.match(exported, /FWD_EXECUTABLE=.*\/releases\/v1\.2\.3\/linux-amd64\/runtime\/bin\/fwd\n$/);
    } else {
      assert.notEqual(result.status, 0, output);
      assert.equal(exported, 'EXISTING_JOB_VALUE=preserved\n');
      if (scenario === 'missing-token' || scenario === 'old-python') assert.deepEqual(recorded, []);
      if (scenario === 'missing-version' || scenario === 'invalid-version') {
        assert.deepEqual(recorded, []);
        assert.match(output, /FWD_VERSION/);
      }
      if (scenario === 'missing-token') assert.match(output, /MPRLAB_GATEWAY_READ_TOKEN/);
      if (scenario === 'download-failure') assert.match(output, /Error 23/);
      if (scenario === 'install-failure') assert.match(output, /Error 17/);
      if (scenario === 'missing-digest' || scenario === 'digest-mismatch') {
        assert.match(output, /digest/);
        assert.deepEqual(recorded.map(row => row.role), ['gh', 'gh']);
      }
      if (scenario === 'wrong-version' || scenario === 'wrong-contract') assert.match(output, /selected Gateway runtime/);
    }
    console.log(`Hosted runtime setup contract passed: ${scenario}.`);
  }
} finally { rmSync(fixture, { recursive: true, force: true }); }
