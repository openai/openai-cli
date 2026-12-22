'use strict';

const fs = require('node:fs');
const path = require('node:path');

// Check parents before children, starting at the trusted checkout. The
// launcher reopens these files by name after checking their contents.
function checkedStat(file) {
  const stat = fs.lstatSync(file);
  // Git Bash uses Windows ACLs. Node's POSIX mode bits cannot describe them.
  if (process.platform !== 'win32' &&
      ((stat.uid !== process.geteuid() && stat.uid !== 0) || (stat.mode & 0o022))) {
    throw new Error('Unsafe Steady cache permissions. Reinstall in a private checkout.');
  }
  return stat;
}

module.exports = checkedStat;

if (require.main === module) {
  const [cache, runtime, binary] = process.argv.slice(2);
  if (!checkedStat(cache).isDirectory()) throw new Error('Invalid Steady cache directory');
  if (runtime) {
    if (!checkedStat(runtime).isDirectory() ||
        !checkedStat(path.join(runtime, 'deno.zip')).isFile() ||
        !checkedStat(path.join(runtime, binary)).isFile()) {
      throw new Error('Invalid Steady runtime files');
    }
  }
}
