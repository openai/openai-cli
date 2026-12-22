'use strict';

const assert = require('node:assert/strict');
const { execFileSync, spawn, spawnSync } = require('node:child_process');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');

if (process.argv[2] === 'serve') {
  fs.writeFileSync('child.pid', String(process.pid));
  if (process.env.STARTUP_CASE === 'occupied') {
    console.error('port occupied');
    process.exit(1);
  }
  // Each fixture exits when its test removes its private lifetime file.
  setInterval(() => {
    const lifetime = process.env.STARTUP_LIFETIME;
    if (!fs.existsSync(lifetime)) {
      if (fs.existsSync(path.dirname(lifetime))) fs.writeFileSync(lifetime + '.stopped', '');
      process.exit(process.env.STARTUP_CASE === 'race' ? 19 : 0);
    }
  }, 25);
  setTimeout(() => process.exit(2), 60000).unref();
  if (process.env.STARTUP_CASE === 'race') return;
  if (process.env.STARTUP_CASE === 'stall') process.on('SIGTERM', () => {});
  const server = http.createServer((request, response) => {
    assert.equal(request.url, '/_x-steady/health');
    fs.appendFileSync('probes', '.');
    if (process.env.STARTUP_CASE === 'stall') {
      response.writeHead(200, { 'Content-Length': '4' });
      response.write('x');
      return;
    }
    if (process.env.STARTUP_CASE === 'slow') {
      setTimeout(() => response.end('ok'), 1350);
    } else {
      response.end('ok');
    }
  });
  server.listen(0, '127.0.0.1', () => fs.writeFileSync('port', String(server.address().port)));
} else {
  main().catch((error) => { console.error(error); process.exitCode = 1; });
}

async function main() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'steady-startup-'));
  const repo = path.resolve(__dirname, '../..');
  const childPID = path.join(root, 'child.pid');
  const portFile = path.join(root, 'port');
  const probeFile = path.join(root, 'probes');
  const executable = (file, content) => fs.writeFileSync(path.join(root, file), content, { mode: 0o755 });
  const curl = execFileSync('bash', ['-c', 'command -v curl'], { encoding: 'utf8' }).trim();
  let lifetime;
  let sequence = 0;
  let otherServer;
  const peers = new Set();
  async function waitUntil(predicate) {
    const deadline = Date.now() + 2000;
    while (!predicate()) {
      assert.ok(Date.now() < deadline, 'Timed out waiting for fixture state');
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
  }
  function childExited() {
    const pid = Number(fs.readFileSync(childPID));
    try { process.kill(pid, 0); } catch (error) {
      if (error.code === 'ESRCH') return true;
      throw error;
    }
    return false;
  }
  async function run(script, mode, ...args) {
    let output = '';
    lifetime = path.join(root, 'lifetime-' + sequence++);
    fs.writeFileSync(lifetime, '');
    fs.rmSync(childPID, { force: true });
    const launcher = spawn('bash', ['scripts/' + script, ...args], {
      cwd: root, env: { ...process.env, PATH: path.join(root, 'bin') + path.delimiter + process.env.PATH,
        STARTUP_CURL: curl, STARTUP_FIXTURE: __filename, STARTUP_LIFETIME: lifetime,
        STARTUP_CASE: mode, TEST_API_BASE_URL: '', SKIP_WINDOWS_TEST_COMPILE: '1' },
    });
    launcher.stdout.on('data', (data) => { output += data; });
    launcher.stderr.on('data', (data) => { output += data; });
    const timer = setTimeout(() => launcher.kill('SIGKILL'), 38000);
    try {
      const status = await new Promise((resolve, reject) => {
        launcher.once('error', reject);
        launcher.once('close', (code, signal) => signal ? reject(new Error(signal + ': ' + output)) : resolve(code));
      });
      return { status, output };
    } finally {
      clearTimeout(timer);
    }
  }
  try {
    for (const dir of ['scripts/steady', 'bin', 'api_reference']) fs.mkdirSync(path.join(root, dir), { recursive: true });
    for (const file of ['scripts/mock', 'scripts/test']) fs.copyFileSync(path.join(repo, file), path.join(root, file));
    fs.writeFileSync(path.join(root, '.castiron.stats.yml'), 'openapi_transformed_spec_hash: 99914b932bd37a50b983c5e7c90ae93b\n');
    fs.writeFileSync(path.join(root, 'api_reference/openapi.transformed.yml'), '{}');
    // Sourcing from a shell conditional suppresses errexit in the entire script.
    executable('scripts/steady/install', '#!/bin/sh\nexit 1\n');
    fs.writeFileSync(path.join(root, 'scripts/steady/settings'), 'touch unexpected-settings; exit 1\n');
    const failed = spawnSync('bash', ['-c', 'source ./scripts/mock --daemon || exit 1'], {
      cwd: root, timeout: 5000, encoding: 'utf8',
    });
    assert.ifError(failed.error);
    assert.equal(failed.status, 1, failed.stderr);
    assert.equal(fs.existsSync(path.join(root, 'unexpected-settings')), false);

    executable('scripts/steady/install', '#!/bin/sh\necho "$PWD/bin/steady"\n');
    fs.writeFileSync(path.join(root, 'scripts/steady/settings'), 'DENO_DIRECTORY=/usr/bin\nDENO_BINARY=true\nSTEADY_SOURCE=.\n');
    executable('bin/steady', '#!/bin/sh\nexec node "$STARTUP_FIXTURE" serve\n');
    executable('bin/curl', '#!/bin/sh\n[ -s port ] || exit 7\nexec "$STARTUP_CURL" --connect-to "127.0.0.1:4010:127.0.0.1:$(cat port)" "$@"\n');
    executable('bin/go', '#!/bin/sh\nprintf "%s\\n" "$@" > go.args\nexit 23\n');
    executable('bin/lsof', '#!/bin/sh\ntouch unexpected-lsof\nexit 1\n');

    const started = await run('mock', 'slow', 'fixture.json', '--daemon');
    assert.equal(started.status, 0, started.output);
    assert.equal(childExited(), false);
    fs.unlinkSync(lifetime);
    await waitUntil(() => fs.existsSync(lifetime + '.stopped'));
    fs.unlinkSync(portFile);
    fs.unlinkSync(probeFile);

    const owned = await run('test', 'ready', '-run', 'name with spaces');
    assert.equal(owned.status, 23, owned.output);
    assert.equal(fs.readFileSync(path.join(root, 'go.args'), 'utf8'), 'test\n./...\n-run\nname with spaces\n');
    assert.ok(childExited(), 'The test runner must reap its own daemon');
    fs.unlinkSync(portFile);
    fs.unlinkSync(probeFile);

    const start = Date.now();
    const timedOut = await run('mock', 'stall', 'fixture.json', '--daemon');
    assert.equal(timedOut.status, 1, timedOut.output);
    assert.match(timedOut.output, /Timed out/);
    const elapsed = Date.now() - start;
    assert.ok(elapsed >= 29500 && elapsed < 35000, 'Expected the 30-second deadline, took ' + elapsed + 'ms');
    assert.ok(fs.readFileSync(probeFile).length > 0, 'The fixture must receive the stalled request');
    assert.ok(childExited(), 'Timeout must stop even a daemon that ignores SIGTERM');

    let requests = 0;
    let behavior = 'stall';
    let responseError;
    otherServer = http.createServer(async (_, response) => {
      requests++;
      try {
        if (behavior === 'race') {
          await waitUntil(() => fs.existsSync(childPID));
          fs.unlinkSync(lifetime);
          await waitUntil(childExited);
        }
        if (behavior === 'slow') {
          setTimeout(() => response.end('ok'), 1350);
        } else if (behavior === 'unavailable') {
          response.writeHead(503);
          response.end();
        } else if (behavior !== 'stall') {
          response.end('ok');
        }
      } catch (error) {
        responseError = error;
        response.destroy();
      }
    });
    otherServer.on('connection', (socket) => {
      peers.add(socket);
      socket.on('close', () => peers.delete(socket));
    });
    await new Promise((resolve) => otherServer.listen(0, '127.0.0.1', resolve));
    fs.writeFileSync(portFile, String(otherServer.address().port));
    const stalled = await run('test', 'occupied');
    assert.equal(stalled.status, 1, stalled.output);
    assert.match(stalled.output, /Timed out checking the existing Steady server/);
    assert.equal(fs.existsSync(childPID), false, 'A stalled listener already occupies the port');

    behavior = 'unavailable';
    const occupied = await run('test', 'occupied');
    assert.equal(occupied.status, 1, occupied.output);
    assert.match(occupied.output, /port occupied/);
    assert.ok(requests > 0 && otherServer.listening, 'Failed startup must preserve the unrelated listener');
    assert.equal(fs.existsSync(path.join(root, 'unexpected-lsof')), false);

    behavior = 'slow';
    const reused = await run('test', 'occupied');
    assert.equal(reused.status, 23, reused.output);
    assert.equal(fs.existsSync(childPID), false, 'A healthy listener must be reused');

    behavior = 'race';
    const raced = await run('mock', 'race', 'fixture.json', '--daemon');
    assert.ifError(responseError);
    assert.equal(raced.status, 1, 'A successful response must not hide a dead daemon');
    console.log('Steady startup: readiness, deadline, and owned-child cleanup passed.');
  } finally {
    if (otherServer) otherServer.close();
    for (const socket of peers) socket.destroy();
    fs.rmSync(root, { recursive: true, force: true });
  }
}
