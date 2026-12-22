'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const net = require('node:net');
const { spawn, spawnSync } = require('node:child_process');

const root = path.resolve(__dirname, '../..');
if (process.platform !== 'win32') process.umask(0o077);
const temporary = fs.mkdtempSync(path.join(os.tmpdir(), 'steady fork test '));
const fixture = path.join(temporary, 'checkout');
let child;

function run(args = ['--version']) {
  return spawnSync('bash', [path.join(fixture, 'scripts/run-steady'), ...args], {
    cwd: temporary, encoding: 'utf8', timeout: 30000,
  });
}

function rejects(pattern) {
  const result = run();
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, pattern);
}

function health(port) {
  return new Promise((resolve) => {
    const request = http.get(`http://127.0.0.1:${port}/_x-steady/health`, (response) => {
      response.resume();
      resolve(response.statusCode === 200);
    });
    request.setTimeout(1000, () => request.destroy());
    request.on('error', () => resolve(false));
  });
}

function jsonGet(media) {
  return { get: { responses: { 200: { description: 'OK', content: { 'application/json': media } } } } };
}

async function main() {
  const startup = spawnSync(process.execPath, [path.join(__dirname, 'startup.test.cjs')], { stdio: 'inherit' });
  assert.equal(startup.status, 0, 'Daemon startup and cleanup must succeed');
  const publication = spawnSync(process.execPath, [path.join(__dirname, 'publication.test.cjs')], { stdio: 'inherit' });
  assert.equal(publication.status, 0, 'Concurrent publication must succeed');
  fs.mkdirSync(path.join(fixture, 'scripts/steady'), { recursive: true });
  for (const file of ['scripts/run-steady', 'scripts/steady/settings', 'scripts/steady/cache-permissions.cjs', 'scripts/steady/source-sha256.cjs', 'scripts/steady/manifest.json']) {
    fs.copyFileSync(path.join(root, file), path.join(fixture, file));
  }
  rejects(/Missing/);

  const installed = spawnSync('bash', [path.join(root, 'scripts/steady/install')], { stdio: 'inherit' });
  assert.equal(installed.status, 0, 'Pinned source installation must succeed');
  const cache = spawnSync(process.execPath, [path.join(__dirname, 'cache.test.cjs')], { stdio: 'inherit' });
  assert.equal(cache.status, 0, 'Executable cache poisoning regression must pass');
  const copied = spawnSync('cp', ['-R', path.join(root, 'scripts/steady/.cache'), path.join(fixture, 'scripts/steady/.cache')]);
  assert.equal(copied.status, 0);
  const version = run();
  assert.equal(version.status, 0, version.stderr);
  assert.match(version.stdout, /^steady \d+\.\d+\.\d+\s*$/);

  const configured = spawnSync('bash', [
    '-c',
    'STEADY_ROOT="$1"; source "$STEADY_ROOT/scripts/steady/settings"; printf "%s\\n%s\\n%s\\n" "$STEADY_SOURCE" "$DENO_DIRECTORY" "$DENO_DIR"',
    'steady-settings', fixture,
  ], { encoding: 'utf-8' });
  assert.equal(configured.status, 0, configured.stderr);
  const [source, runtime, deps] = configured.stdout.trim().split(/\r?\n/);
  const gitConfig = path.join(source, '.git/config');
  const originalConfig = fs.readFileSync(gitConfig);
  const marker = path.join(temporary, 'hook-ran');
  const hook = path.join(source, '.git/test-fsmonitor');
  fs.writeFileSync(hook, `#!/bin/sh\nprintf called > "${marker}"\n`, { mode: 0o755 });
  fs.appendFileSync(gitConfig, `\n[core]\n\tfsmonitor = ${JSON.stringify(hook)}\n`);
  assert.equal(run().status, 0, 'Cached Git metadata must not affect verification');
  assert.equal(fs.existsSync(marker), false, 'Verification must not execute cached Git hooks');
  fs.writeFileSync(gitConfig, originalConfig);
  fs.unlinkSync(hook);

  const entry = path.join(source, 'cmd/steady.ts');
  const original = fs.readFileSync(entry);
  fs.appendFileSync(entry, '\nthrow new Error("unexpected source execution");\n');
  rejects(/Steady source has local changes/);
  fs.writeFileSync(entry, original);

  const binary = path.join(runtime, process.platform === 'win32' ? 'deno.exe' : 'deno');
  fs.renameSync(binary, `${binary}.saved`);
  fs.writeFileSync(binary, '#!/bin/sh\necho unexpected-runtime-execution\n', { mode: 0o755 });
  rejects(/Deno executable checksum mismatch/);
  fs.unlinkSync(binary);
  fs.renameSync(`${binary}.saved`, binary);

  const archive = path.join(runtime, 'deno.zip');
  fs.renameSync(archive, `${archive}.saved`);
  fs.writeFileSync(archive, 'invalid archive');
  rejects(/Deno archive checksum mismatch/);
  fs.unlinkSync(archive);
  fs.renameSync(`${archive}.saved`, archive);

  assert.notEqual(run(['missing spec.yaml']).status, 0);
  const spec = 'spec with spaces.json';
  const paths = { '/hello': jsonGet({ example: { hello: 'world' } }) };
  const cursors = [
    ['next_page', { anyOf: [{ type: 'string' }, { type: 'null' }], example: 'old-token' }],
    ['next', { type: ['string', 'null'], examples: ['old-token'] }],
    ['next', { type: 'string', nullable: true }],
  ];
  for (const [index, [field, cursor]] of cursors.entries()) {
    const properties = {
      data: { type: 'array', items: { type: 'string', example: 'row' } },
      has_more: { type: 'boolean', example: true }, last_id: { type: 'string', example: 'last' },
      [field]: cursor,
    };
    paths['/page' + index] = jsonGet({ schema: { type: 'object', properties, required: Object.keys(properties) } });
  }
  const input = path.join(temporary, 'input.json');
  function withFixtures(paths) {
    fs.writeFileSync(input, JSON.stringify({
      openapi: '3.0.3', info: { title: 'Synthetic test', version: '1' }, paths,
    }));
    const generated = spawnSync(binary, ['run', '--no-code-cache', '--cached-only', '--frozen', '--config',
      path.join(source, 'deno.json'), '--allow-read=' + input, path.join(__dirname, 'list-fixtures.mjs'), input],
    { env: { ...process.env, DENO_DIR: deps, DENO_EMIT_CACHE_MODE: 'disable' }, encoding: 'utf8' });
    assert.equal(generated.status, 0, generated.stderr);
    return JSON.parse(generated.stdout);
  }

  const binaryMedia = { schema: { type: 'string', format: 'binary' } };
  function speech(media) {
    const content = { 'application/octet-stream': binaryMedia, 'text/event-stream': media };
    return { post: { responses: { 200: { description: 'OK', content } } } };
  }
  paths['/audio/speech'] = speech({ schema: { type: 'object' } });
  const generated = withFixtures(paths);
  const content = generated.paths['/audio/speech'].post.responses[200].content;
  assert.deepEqual(content['application/octet-stream'], binaryMedia);
  assert.deepEqual(content['text/event-stream'].example.map(({ data }) => data.type),
    ['speech.audio.delta', 'speech.audio.done']);
  for (const media of [{ example: 'custom' }, { examples: { custom: { value: 'existing' } } }]) {
    const explicit = { '/audio/speech': speech(media) };
    assert.deepEqual(withFixtures(explicit).paths, explicit);
  }
  fs.writeFileSync(path.join(temporary, spec), JSON.stringify(generated));
  const listener = net.createServer();
  await new Promise((resolve) => listener.listen(0, '127.0.0.1', resolve));
  const port = listener.address().port;
  await new Promise((resolve) => listener.close(resolve));
  child = spawn('bash', [path.join(fixture, 'scripts/run-steady'), spec, '--host', '127.0.0.1', '-p', String(port)], {
    cwd: temporary, stdio: ['ignore', 'pipe', 'pipe'],
  });
  let output = '';
  child.stdout.on('data', (data) => { output += data; });
  child.stderr.on('data', (data) => { output += data; });
  let ready = false;
  for (let attempt = 0; attempt < 150; attempt++) {
    if (await health(port)) { ready = true; break; }
    if (child.exitCode !== null) break;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  assert.ok(ready, output);
  for (const [index, [field]] of cursors.entries()) {
    const response = spawnSync('curl', ['--noproxy', '*', '--fail', '--silent',
      'http://127.0.0.1:' + port + '/page' + index], { encoding: 'utf8' });
    assert.equal(response.status, 0, response.stderr);
    assert.deepEqual(JSON.parse(response.stdout), { data: ['row'], has_more: false, last_id: 'last', [field]: null });
  }
  const exited = new Promise((resolve) => child.once('exit', resolve));
  child.kill('SIGTERM');
  await Promise.race([exited, new Promise((_, reject) => {
    const timer = setTimeout(() => reject(new Error('Steady did not stop after SIGTERM')), 5000);
    timer.unref();
  })]);
  assert.equal(await health(port), false, 'SIGTERM must stop the server');
  console.log('Pinned Steady: install, offline launch, integrity, relative paths, health, and cleanup passed.');
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
}).finally(() => {
  if (child && child.exitCode === null) child.kill('SIGKILL');
  fs.rmSync(temporary, { recursive: true, force: true });
});
