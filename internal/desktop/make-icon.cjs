// Regenerate from the same artwork as the browser favicon with
// go generate ./internal/desktop (Windows, sharp 0.35.6, LLVM tools on PATH).
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const sharp = require('sharp');

async function icon() {
  const source = path.join(__dirname, '../../web/mark.svg');
  const sizes = [16, 20, 24, 32, 40, 48, 64, 96, 128, 256];
  // ICONDIR followed by one ICONDIRENTRY per PNG payload.
  const header = Buffer.alloc(6 + sizes.length * 16);
  header.writeUInt16LE(1, 2);
  header.writeUInt16LE(sizes.length, 4);
  const parts = [header];
  let offset = header.length;
  for (const [index, size] of sizes.entries()) {
    const png = await sharp(source, { density: 576 }).resize(size, size).png().toBuffer();
    const entry = 6 + index * 16;
    header[entry] = header[entry + 1] = size % 256;
    header.writeUInt16LE(1, entry + 4);
    header.writeUInt16LE(32, entry + 6);
    header.writeUInt32LE(png.length, entry + 8);
    header.writeUInt32LE(offset, entry + 12);
    offset += png.length;
    parts.push(png);
  }
  return Buffer.concat(parts);
}

async function generate() {
  const ico = await icon();
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'diffrail-icon-'));
  const run = (cmd, ...args) => execFileSync(cmd, args, { cwd, windowsHide: true, stdio: 'inherit' });
  try {
    fs.writeFileSync(path.join(cwd, 'mark.ico'), ico);
    fs.writeFileSync(path.join(cwd, 'mark.rc'), 'LANGUAGE 0, 0\n1 ICON "mark.ico"\n');
    run('llvm-rc', '/no-preprocess', '/FO', 'mark.res', 'mark.rc');
    for (const [arch, machine] of Object.entries({ amd64: 'X64', arm64: 'ARM64' })) {
      const out = path.join(__dirname, 'icon_windows_' + arch + '.syso');
      run('llvm-cvtres', '/TIMESTAMP:0', '/MACHINE:' + machine, '/OUT:' + out, 'mark.res');
    }
  } finally {
    for (const file of ['mark.rc', 'mark.ico', 'mark.res']) fs.rmSync(path.join(cwd, file), { force: true });
    fs.rmdirSync(cwd);
  }
}

generate().catch(error => { console.error(error); process.exitCode = 1; });
