'use strict';

// Offline regression using the pinned runtime and synthetic, credential-free source.
// Optional argument: an installed runtime directory containing deno and deno.zip.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const { spawnSync, spawn } = require('node:child_process');
const { createHash } = require('node:crypto');

const root = path.resolve(__dirname, '../..');
if (process.platform !== 'win32') process.umask(0o077);
const temporary = fs.mkdtempSync(path.join(os.tmpdir(), "steady cache $() ' ; test "));
const fixture = path.join(temporary, 'checkout');
const env = { PATH: process.env.PATH, HOME: temporary, DENO_NO_UPDATE_CHECK: '1' };
// Git Bash and the Windows runtime need these operating-system paths.
for (const key of ['SystemRoot', 'SYSTEMROOT', 'WINDIR', 'COMSPEC', 'PATHEXT']) {
  if (process.env[key]) env[key] = process.env[key];
}

function command(binary, args, options = {}) {
  const result = spawnSync(binary, args, { env, encoding: 'utf8', timeout: 30000, ...options, shell: false });
  assert.ifError(result.error);
  return result;
}
function succeeds(result) {
  assert.equal(result.status, 0, result.stderr);
  return result.stdout.trim();
}
function settings(checkout) {
  // Keep the fixed script on stdin and checkout paths in positional arguments.
  return succeeds(command('bash', ['-s', '--', checkout], {
    input: 'STEADY_ROOT="$1"; source "$STEADY_ROOT/scripts/steady/settings"; printf "%s\\n%s\\n%s\\n" "$STEADY_SOURCE" "$DENO_DIRECTORY" "$DENO_DIR"',
  })).split(/\r?\n/);
}
function digest(file) {
  return createHash('sha256').update(fs.readFileSync(file)).digest('hex');
}

async function main() {
  fs.mkdirSync(path.join(fixture, 'scripts/steady'), { recursive: true });
  for (const file of ['scripts/run-steady', 'scripts/steady/settings', 'scripts/steady/cache-permissions.cjs', 'scripts/steady/source-sha256.cjs', 'scripts/steady/manifest.json']) {
    fs.copyFileSync(path.join(root, file), path.join(fixture, file));
  }
  const [source, runtime, deps] = settings(fixture);
  const installed = process.argv[2] || settings(root)[1];
  const binaryName = process.platform === 'win32' ? 'deno.exe' : 'deno';
  const binary = path.join(runtime, binaryName);
  fs.mkdirSync(runtime, { recursive: true });
  for (const file of [binaryName, 'deno.zip']) {
    fs.copyFileSync(path.join(installed, file), path.join(runtime, file));
  }
  fs.chmodSync(binary, 0o755);
  fs.mkdirSync(path.join(source, 'cmd'), { recursive: true });
  fs.writeFileSync(path.join(source, 'deno.json'), '{}\n');
  fs.writeFileSync(path.join(source, 'deno.lock'), '{"version":"5"}\n');
  const entry = path.join(source, 'cmd/steady.ts');
  const original = 'const message: string = "ORIGINAL"; console.log(message);\n';
  fs.writeFileSync(entry, original);
  const manifestPath = path.join(fixture, 'scripts/steady/manifest.json');
  const manifest = JSON.parse(fs.readFileSync(manifestPath));
  manifest.steady.sha256 = succeeds(command(process.execPath, [path.join(root, 'scripts/steady/source-sha256.cjs'), source]));
  fs.writeFileSync(manifestPath, JSON.stringify(manifest));
  const args = ['run', '--no-code-cache', '--cached-only', '--frozen', '--config', path.join(source, 'deno.json'), entry];
  const direct = () => command(binary, args, { env: { ...env, DENO_DIR: deps, DENO_EMIT_CACHE_MODE: 'normal' } });
  // Deliberately try to override the safe setting from the caller's environment.
  const launcherEnv = { ...env, DENO_EMIT_CACHE_MODE: 'normal' };
  const launch = () => command('bash', [path.join(fixture, 'scripts/run-steady')], { env: launcherEnv, cwd: temporary });

  assert.equal(succeeds(launch()), 'ORIGINAL', 'Empty offline cache must work for local source');
  if (process.platform !== 'win32') {
    const cache = path.dirname(runtime);
    for (const file of [cache, runtime, binary, path.join(runtime, 'deno.zip'), source, path.dirname(entry), entry]) {
      const previous = fs.statSync(file).mode & 0o777;
      try {
        fs.chmodSync(file, previous | 0o020);
        const result = launch();
        assert.notEqual(result.status, 0, `Accepted shared write access to ${file}`);
        assert.match(result.stderr, /Steady cache permissions/);
        assert.equal(result.stdout, '');
      } finally {
        fs.chmodSync(file, previous);
      }
    }
    const archive = path.join(runtime, 'deno.zip');
    fs.renameSync(archive, archive + '.saved');
    try {
      fs.symlinkSync(archive + '.saved', archive);
      assert.notEqual(launch().status, 0, 'Expected a regular archive');
    } finally {
      fs.unlinkSync(archive);
      fs.renameSync(archive + '.saved', archive);
    }
    assert.equal(succeeds(launch()), 'ORIGINAL');
  }
  assert.equal(fs.existsSync(path.join(deps, 'v8_code_cache_v2')), false, 'Launcher must not create a V8 executable cache');
  assert.equal(succeeds(direct()), 'ORIGINAL');
  function findEmit(directory) {
    for (const name of fs.readdirSync(directory)) {
      const file = path.join(directory, name);
      if (fs.statSync(file).isDirectory()) {
        const found = findEmit(file);
        if (found) return found;
      } else if (name === 'steady.ts.js') return file;
    }
  }
  const emitted = findEmit(path.join(deps, 'gen'));
  assert.ok(emitted, 'Pinned runtime must produce an emit for the regression');
  const clean = fs.readFileSync(emitted, 'utf8');
  const originalMetadata = clean.match(/denoCacheMetadata=(\d+),(\d+)/);
  assert.ok(originalMetadata, 'Recheck cache format when upgrading the runtime');
  fs.writeFileSync(emitted, clean.replace('ORIGINAL', 'CACHE_SUBSTITUTION'));
  assert.equal(succeeds(direct()), 'ORIGINAL', 'An ordinary edit alone is insufficient');
  // Generate a valid replacement emit checksum, then restore the source before
  // the victim invocation. The attacker controls only cache bytes at that point.
  fs.writeFileSync(entry, original.replace('ORIGINAL', 'CACHE_SUBSTITUTION'));
  assert.equal(succeeds(direct()), 'CACHE_SUBSTITUTION');
  const replacement = fs.readFileSync(emitted, 'utf8');
  fs.writeFileSync(entry, original);
  fs.writeFileSync(emitted, replacement.replace(/denoCacheMetadata=\d+,/, `denoCacheMetadata=${originalMetadata[1]},`));
  const sourceHash = digest(entry);
  const runtimeHash = digest(binary);
  assert.equal(succeeds(direct()), 'CACHE_SUBSTITUTION', 'Positive control must reproduce the original vulnerability');
  assert.equal(succeeds(launch()), 'ORIGINAL', 'Public launcher must ignore forged executable cache');
  assert.equal(digest(entry), sourceHash);
  assert.equal(digest(binary), runtimeHash);
  assert.match(fs.readFileSync(emitted, 'utf8'), /CACHE_SUBSTITUTION/, 'Launch must not repair or consume the shared emit');

  // Even invalid V8 cache bytes are unnecessary: execution should not open or
  // replace this database when --no-code-cache is selected.
  const v8 = path.join(deps, 'v8_code_cache_v2');
  fs.writeFileSync(v8, 'untrusted executable cache');
  const v8Hash = digest(v8);
  assert.equal(succeeds(launch()), 'ORIGINAL');
  assert.equal(digest(v8), v8Hash);

  await Promise.all(Array.from({ length: 4 }, () => new Promise((resolve, reject) => {
    const child = spawn('bash', [path.join(fixture, 'scripts/run-steady')], { env: launcherEnv, cwd: temporary, timeout: 30000 });
    let stdout = '', stderr = '';
    child.stdout.on('data', (data) => { stdout += data; });
    child.stderr.on('data', (data) => { stderr += data; });
    child.on('error', reject);
    child.on('exit', (code) => {
      try { assert.equal(code, 0, stderr); assert.equal(stdout.trim(), 'ORIGINAL'); resolve(); }
      catch (error) { reject(error); }
    });
  })));

  // Reject both existing and dangling cache links, without modifying targets.
  fs.renameSync(deps, `${deps}.saved`);
  fs.symlinkSync(`${deps}.saved`, deps, 'junction');
  let result = launch();
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /Invalid or linked Deno dependency cache/);
  fs.unlinkSync(deps);
  if (process.platform !== 'win32') {
    fs.symlinkSync(`${deps}.missing`, deps);
    result = launch();
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /Invalid or linked Deno dependency cache/);
    fs.unlinkSync(deps);
  }
  fs.writeFileSync(deps, 'not a directory');
  result = launch();
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /Invalid or linked Deno dependency cache/);
  fs.unlinkSync(deps);
  fs.renameSync(`${deps}.saved`, deps);

  // Exercise actual frozen remote-source integrity and offline reuse, using only
  // a synthetic loopback server. No public registry or credentials are needed.
  const remoteSource = 'export const message: string = "REMOTE_ORIGINAL";\n';
  const server = http.createServer((request, response) => {
    response.setHeader('Content-Type', 'application/typescript');
    response.end(remoteSource);
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  try {
    const url = `http://127.0.0.1:${server.address().port}/dependency.ts`;
    fs.writeFileSync(entry, `import { message } from "${url}"; console.log(message);\n`);
    fs.writeFileSync(path.join(source, 'deno.lock'), JSON.stringify({
      version: '5', remote: { [url]: createHash('sha256').update(remoteSource).digest('hex') },
    }));
    manifest.steady.sha256 = succeeds(command(process.execPath, [path.join(root, 'scripts/steady/source-sha256.cjs'), source]));
    fs.writeFileSync(manifestPath, JSON.stringify(manifest));
    await new Promise((resolve, reject) => {
      const child = spawn(binary, ['cache', '--allow-import=127.0.0.1:' + server.address().port, '--frozen', '--config', path.join(source, 'deno.json'), entry], {
        env: { ...env, DENO_DIR: deps, DENO_EMIT_CACHE_MODE: 'disable' }, timeout: 30000,
      });
      let stderr = '';
      child.stderr.on('data', (data) => { stderr += data; });
      child.on('error', reject);
      child.on('exit', (code) => code === 0 ? resolve() : reject(new Error(stderr)));
    });
  } finally {
    await new Promise((resolve) => server.close(resolve));
  }
  assert.equal(succeeds(launch()), 'REMOTE_ORIGINAL', 'Frozen cached dependencies must work with the server stopped');
  function poisonRemote(directory) {
    for (const name of fs.readdirSync(directory)) {
      const file = path.join(directory, name);
      if (fs.statSync(file).isDirectory()) {
        if (poisonRemote(file)) return true;
      } else {
        const bytes = fs.readFileSync(file, 'utf8');
        if (bytes.startsWith(remoteSource)) {
          fs.writeFileSync(file, bytes.replace('REMOTE_ORIGINAL', 'REMOTE_POISONED'));
          return true;
        }
      }
    }
    return false;
  }
  assert.ok(poisonRemote(path.join(deps, 'remote')), 'Must locate the actual cached dependency source');
  result = launch();
  assert.notEqual(result.status, 0, 'Frozen lockfile must reject poisoned dependency source');
  assert.match(result.stderr, /[Ii]ntegrity|checksum/);
  assert.doesNotMatch(result.stdout, /REMOTE_POISONED/);

  // Keep the launcher's exec behavior: exit codes and termination reach callers
  // without introducing a wrapper process or temporary-cache cleanup lifecycle.
  fs.writeFileSync(entry, 'Deno.exit(23);\n');
  manifest.steady.sha256 = succeeds(command(process.execPath, [path.join(root, 'scripts/steady/source-sha256.cjs'), source]));
  fs.writeFileSync(manifestPath, JSON.stringify(manifest));
  assert.equal(launch().status, 23);
  if (process.platform !== 'win32') {
    fs.writeFileSync(entry, 'console.log("READY"); setInterval(() => {}, 1000);\n');
    manifest.steady.sha256 = succeeds(command(process.execPath, [path.join(root, 'scripts/steady/source-sha256.cjs'), source]));
    fs.writeFileSync(manifestPath, JSON.stringify(manifest));
    await new Promise((resolve, reject) => {
      const child = spawn('bash', [path.join(fixture, 'scripts/run-steady')], { env: launcherEnv });
      const timer = setTimeout(() => { child.kill('SIGKILL'); reject(new Error('Launcher did not stop')); }, 30000);
      let output = '';
      child.stdout.on('data', (data) => {
        output += data;
        if (output.includes('READY')) child.kill('SIGTERM');
      });
      child.on('error', (error) => { clearTimeout(timer); reject(error); });
      child.on('exit', (code, signal) => {
        clearTimeout(timer);
        try { assert.equal(signal, 'SIGTERM'); resolve(); }
        catch (error) { reject(error); }
      });
    });
  }

  fs.appendFileSync(entry, '// source tampering\n');
  result = launch();
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /Steady source has local changes/);
  console.log('Steady cache: positive exploit control, safe offline launch, environment override, V8 bypass, concurrent launches, cache links, invalid paths, frozen remote integrity, exit status, termination, and source integrity passed.');
}
main().catch((error) => { console.error(error); process.exitCode = 1; }).finally(() => {
  fs.rmSync(temporary, { recursive: true, force: true });
});
