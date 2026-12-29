
var fs = require('fs');
function log(s){ fs.writeSync(1, String(s) + '\n'); }
function die(s){ log('LOADER_ERR ' + s); process.exit(1); }

var STUB = new Buffer('sEAt6WTAj+IAAJzlBBCc5QggnOUMMJzlEECc5RRQnOUYcJzlHMCc5QwAV+EEAAAKAcCM4gwAV+EGAAAKAAAA77CAvegEMJDkBDCB5AQgUuL7//8asIC96ADAoOEB0KDhAACg4wAQoOMA4KDjHP8v4REREREiIiIiMzMzM0RERERVVVVVZmZmZnd3d3f+//9/', 'base64');
var MAILBOX_OFF = 0x70;
var MARKER = 0x7ffffffe;
var MAP_PRIVATE = 0x02, MAP_FIXED = 0x10, MAP_ANON = 0x20;
var MAPFLAGS = MAP_PRIVATE | MAP_FIXED | MAP_ANON;
var PAGE = 4096;

function alignDown(x){ return Math.floor(x / PAGE) * PAGE; }
function alignUp(x){ return Math.ceil(x / PAGE) * PAGE; }
function align8(x){ return Math.floor(x / 8) * 8; }

var argv = [];
if (process.env.ELFLOAD_ARGV) {
  try { argv = JSON.parse(process.env.ELFLOAD_ARGV); } catch (e) { die('bad ELFLOAD_ARGV'); }
} else {
  argv = process.argv.slice(1);
}
if (!argv.length) die('usage: node -e loader.js <elf> [args...]');
var elfPath = argv[0];
log('LOADER elf=' + elfPath + ' argc=' + argv.length);

var memfd = fs.openSync('/proc/self/mem', 'r+');
var mapsTxt = fs.readFileSync('/proc/self/maps', 'utf8');
var lines = mapsTxt.trim().split('\n');
var maps = [];
for (var i = 0; i < lines.length; i++) {
  var m = lines[i].match(/^([0-9a-f]+)-([0-9a-f]+)\s+(\S+)\s+([0-9a-f]+)\s+(\S+)\s+(\d+)\s*(.*)$/);
  if (!m) continue;
  maps.push({ start: parseInt(m[1], 16), end: parseInt(m[2], 16), perms: m[3], off: parseInt(m[4], 16), dev: m[5], ino: parseInt(m[6], 10), path: m[7] });
}
var reserved = [];
function overlaps(a, b) {
  var i;
  for (i = 0; i < maps.length; i++) {
    if (a < maps[i].end && b > maps[i].start) return 'map ' + lines[i];
  }
  for (i = 0; i < reserved.length; i++) {
    if (a < reserved[i].end && b > reserved[i].start) return 'reserved 0x' + reserved[i].start.toString(16) + '-0x' + reserved[i].end.toString(16);
  }
  return null;
}
function reserve(a, b){ reserved.push({ start: a, end: b }); }
function findFreeLow(size) {
  var cand = 0x10000000;
  while (cand + size <= 0x70000000) {
    if (!overlaps(cand, cand + size)) return cand;
    cand += 0x100000;
  }
  die('no free low region size=0x' + size.toString(16));
}

// ---- parse ELF32 LE ARM ----
var elfFd = fs.openSync(elfPath, 'r');
var hdr = new Buffer(52);
if (fs.readSync(elfFd, hdr, 0, 52, 0) !== 52) die('short elf header');
if (hdr.readUInt32LE(0) !== 0x464c457f) die('not ELF');
if (hdr[4] !== 1 || hdr[5] !== 1) die('not ELF32 LE');
if (hdr.readUInt16LE(0x12) !== 40) die('not ARM');
var e_entry = hdr.readUInt32LE(0x18);
var e_phoff = hdr.readUInt32LE(0x1c);
var e_phentsize = hdr.readUInt16LE(0x2a);
var e_phnum = hdr.readUInt16LE(0x2c);
if (e_phnum === 0 || e_phnum > 128 || e_phentsize < 32) die('bad phdr');
var phBuf = new Buffer(e_phnum * e_phentsize);
if (fs.readSync(elfFd, phBuf, 0, phBuf.length, e_phoff) !== phBuf.length) die('short phdr');
var loads = [];
var phdrVaddr = 0;
for (i = 0; i < e_phnum; i++) {
  var po = i * e_phentsize;
  var ptype = phBuf.readUInt32LE(po);
  var poff = phBuf.readUInt32LE(po + 4);
  var pvaddr = phBuf.readUInt32LE(po + 8);
  var pfilesz = phBuf.readUInt32LE(po + 16);
  var pmemsz = phBuf.readUInt32LE(po + 20);
  var pflags = phBuf.readUInt32LE(po + 24);
  if (ptype === 1) {
    if (pmemsz < pfilesz) die('memsz<filesz');
    if (pmemsz === 0) continue;
    loads.push({ off: poff, vaddr: pvaddr, filesz: pfilesz, memsz: pmemsz, flags: pflags, start: alignDown(pvaddr), end: alignUp(pvaddr + pmemsz) });
  } else if (ptype === 6) {
    phdrVaddr = pvaddr;
  }
}
if (!loads.length) die('no PT_LOAD');
if (!phdrVaddr) {
  var phEnd = e_phoff + e_phnum * e_phentsize;
  for (i = 0; i < loads.length; i++) {
    if (e_phoff >= loads[i].off && phEnd <= loads[i].off + loads[i].filesz) {
      phdrVaddr = loads[i].vaddr + (e_phoff - loads[i].off);
      break;
    }
  }
}
for (i = 0; i < loads.length; i++) {
  var s = loads[i];
  var ov = overlaps(s.start, s.end);
  if (ov) die('segment 0x' + s.start.toString(16) + ' overlaps ' + ov);
  reserve(s.start, s.end);
  log('LOADER seg 0x' + s.vaddr.toString(16) + ' filesz=0x' + s.filesz.toString(16) + ' memsz=0x' + s.memsz.toString(16) + ' flags=' + s.flags);
}
log('LOADER entry=0x' + e_entry.toString(16) + ' phdr=0x' + (phdrVaddr >>> 0).toString(16));

// ---- scratch + stack ----
var SCRATCH_SIZE = 0x20000;
var scratchAddr = findFreeLow(SCRATCH_SIZE);
reserve(scratchAddr, scratchAddr + SCRATCH_SIZE);
var STACK_SIZE = 0x200000;
var stackBase = findFreeLow(STACK_SIZE);
reserve(stackBase, stackBase + STACK_SIZE);
log('LOADER scratch=0x' + scratchAddr.toString(16) + ' stack=0x' + stackBase.toString(16));

// ---- libc symbols ----
var libcPath = null, libcBase = 0;
for (i = 0; i < maps.length; i++) {
  var mp = maps[i];
  if (/\/libc(?:-[\d.]+)?\.so(?:\.\d+)?$/.test(mp.path)) {
    var base = mp.start - mp.off;
    if (!libcPath || base < libcBase) { libcPath = mp.path; libcBase = base; }
  }
}
if (!libcPath) die('libc not found in maps');
log('LOADER libc=' + libcPath + ' base=0x' + libcBase.toString(16));
var lib = fs.readFileSync(libcPath);
function cstr(buf, off){ var e = off; while (buf[e] !== 0 && e < buf.length) e++; return buf.toString('ascii', off, e); }
var shoff = lib.readUInt32LE(0x20);
var shents = lib.readUInt16LE(0x2e);
var shnum = lib.readUInt16LE(0x30);
if (!shoff || !shnum) die('libc shdr missing');
var dynsymOff = 0, dynsymSize = 0, dynsymEnt = 0, dynstrOff = 0, dynstrSize = 0;
for (i = 0; i < shnum; i++) {
  var so = shoff + i * shents;
  var stype = lib.readUInt32LE(so + 4);
  if (stype === 11) {
    dynsymOff = lib.readUInt32LE(so + 16);
    dynsymSize = lib.readUInt32LE(so + 20);
    dynsymEnt = lib.readUInt32LE(so + 36);
    var link = lib.readUInt32LE(so + 24);
    var lo = shoff + link * shents;
    dynstrOff = lib.readUInt32LE(lo + 16);
    dynstrSize = lib.readUInt32LE(lo + 20);
  }
}
if (!dynsymOff || !dynstrOff) die('libc dynsym missing');
var syms = {};
for (i = 0; i < dynsymSize / dynsymEnt; i++) {
  var dof = dynsymOff + i * dynsymEnt;
  var nmoff = lib.readUInt32LE(dof);
  var val = lib.readUInt32LE(dof + 4);
  var sz = lib.readUInt32LE(dof + 8);
  var shndx = lib.readUInt16LE(dof + 14);
  if (!nmoff || !shndx) continue;
  var nm = cstr(lib, dynstrOff + nmoff);
  if (!syms[nm]) syms[nm] = { val: val, size: sz };
}
if (!syms.getuid) die('getuid symbol missing');
function symAddr(v){ return (v >= libcBase && v < libcBase + 0x800000) ? v : (libcBase + v) >>> 0; }
var getuidAddr = symAddr(syms.getuid.val);
var donorNames = ['ruserpass', 'wordexp', 'argp_parse', 'getaddrinfo'];
var donorAddr = 0;
for (i = 0; i < donorNames.length; i++) {
  var dn = syms[donorNames[i]];
  if (dn && dn.size >= STUB.length) { donorAddr = symAddr(dn.val); log('LOADER donor=' + donorNames[i] + ' at 0x' + donorAddr.toString(16) + ' size=0x' + dn.size.toString(16)); break; }
}
if (!donorAddr) die('no donor symbol');
if (donorAddr >= 0x7f000000 || getuidAddr >= 0x7f000000) die('libc above 2GB not supported');
function pwriteExact(addr, buf){
  var n = fs.writeSync(memfd, buf, 0, buf.length, addr);
  if (n !== buf.length) die('pwrite short at 0x' + addr.toString(16));
}
pwriteExact(donorAddr, STUB);
var patch = new Buffer(8);
patch.writeUInt32LE(0xe51ff004, 0);
patch.writeUInt32LE(donorAddr >>> 0, 4);
pwriteExact(getuidAddr, patch);
log('LOADER hooked getuid=0x' + getuidAddr.toString(16) + ' -> 0x' + donorAddr.toString(16));

var mailboxAddr = donorAddr + MAILBOX_OFF;
var mailboxBuf = new Buffer(28);
function sys(nr, a, b, c, d, e, f) {
  mailboxBuf.writeUInt32LE((a === undefined ? 0 : a) >>> 0, 0);
  mailboxBuf.writeUInt32LE((b === undefined ? 0 : b) >>> 0, 4);
  mailboxBuf.writeUInt32LE((c === undefined ? 0 : c) >>> 0, 8);
  mailboxBuf.writeUInt32LE((d === undefined ? 0 : d) >>> 0, 12);
  mailboxBuf.writeUInt32LE((e === undefined ? 0 : e) >>> 0, 16);
  mailboxBuf.writeUInt32LE((f === undefined ? 0 : f) >>> 0, 20);
  mailboxBuf.writeUInt32LE(nr >>> 0, 24);
  fs.writeSync(memfd, mailboxBuf, 0, 28, mailboxAddr);
  return process.getuid() >>> 0;
}
function mmapAt(addr, len, prot) {
  var r = sys(192, addr, len, prot, MAPFLAGS, 0xffffffff, 0);
  if (r !== (addr >>> 0)) die('mmap 0x' + addr.toString(16) + ' len=0x' + len.toString(16) + ' failed r=0x' + r.toString(16));
}
function copyWords(src, dst, len) {
  if (!len) return;
  if (len % 4) die('copyWords unaligned');
  sys(MARKER, src, dst, len, 0, 0, 0);
}

mmapAt(scratchAddr, SCRATCH_SIZE, 3);
mmapAt(stackBase, STACK_SIZE, 3);

var CHUNK = 0x10000;
var chunkBuf = new Buffer(CHUNK);
var zero4 = new Buffer(4); zero4.fill(0);
function loadBytes(fd, fileOff, dest, size) {
  var done = 0;
  while (done < size) {
    var n = Math.min(CHUNK, size - done);
    var got = fs.readSync(fd, chunkBuf, 0, n, fileOff + done);
    if (got !== n) die('read short at 0x' + (fileOff + done).toString(16) + ' got=' + got + ' need=' + n);
    var view = chunkBuf.slice(0, n);
    var wn = fs.writeSync(memfd, view, 0, n, scratchAddr);
    if (wn !== n) die('scratch pwrite short');
    var pad = (4 - (n % 4)) % 4;
    if (pad) {
      var z = zero4.slice(0, pad);
      if (fs.writeSync(memfd, z, 0, pad, scratchAddr + n) !== pad) die('pad pwrite short');
    }
    copyWords(scratchAddr, dest + done, n + pad);
    done += n;
  }
}

for (i = 0; i < loads.length; i++) {
  var sg = loads[i];
  mmapAt(sg.start, sg.end - sg.start, 7);
  loadBytes(elfFd, sg.off, sg.vaddr, sg.filesz);
  sys(0x0f0002, sg.start, sg.end, 0, 0, 0, 0);
  log('LOADER loaded seg 0x' + sg.vaddr.toString(16) + ' bytes=0x' + sg.filesz.toString(16) + ' mapped=0x' + sg.start.toString(16) + '-0x' + sg.end.toString(16));
}
fs.closeSync(elfFd);

// ---- build stack ----
var strParts = [];
var strTotal = 0;
function addPart(buf) {
  var item = { buf: buf, len: buf.length, off: strTotal, addr: 0 };
  strParts.push(item);
  strTotal += buf.length;
  return item;
}
function addStr(s) {
  var b = new Buffer(String(s), 'utf8');
  var z = new Buffer(b.length + 1);
  b.copy(z, 0);
  z[b.length] = 0;
  return addPart(z);
}
var argvParts = [];
for (i = 0; i < argv.length; i++) argvParts.push(addStr(argv[i]));
var envKeys = Object.keys(process.env);
var envParts = [];
for (i = 0; i < envKeys.length; i++) envParts.push(addStr(envKeys[i] + '=' + process.env[envKeys[i]]));
var platformPart = addStr('armv7l');
var execfnPart = addStr(argv[0]);
var randBuf = require('crypto').randomBytes(16);
var randPart = addPart(randBuf);

var strBase = stackBase + STACK_SIZE - strTotal;
strBase = Math.floor(strBase / 4) * 4;
var cur = strBase;
for (i = 0; i < strParts.length; i++) { strParts[i].addr = cur; cur += strParts[i].len; }

var auxBuf = fs.readFileSync('/proc/self/auxv');
var auxOrig = [];
for (var ao = 0; ao + 8 <= auxBuf.length; ao += 8) {
  var at = auxBuf.readUInt32LE(ao);
  var av = auxBuf.readUInt32LE(ao + 4);
  if (at === 0) break;
  auxOrig.push([at, av]);
}
var ovr = {};
ovr[3] = phdrVaddr;
ovr[4] = e_phentsize;
ovr[5] = e_phnum;
ovr[6] = PAGE;
ovr[7] = 0;
ovr[8] = 0;
ovr[9] = e_entry;
ovr[15] = platformPart.addr;
ovr[23] = 0;
ovr[25] = randPart.addr;
ovr[31] = execfnPart.addr;
var auxFinal = [];
for (i = 0; i < auxOrig.length; i++) {
  if (ovr[auxOrig[i][0]] !== undefined) continue;
  auxFinal.push([auxOrig[i][0], auxOrig[i][1]]);
}
for (var k in ovr) { if (ovr.hasOwnProperty(k)) auxFinal.push([parseInt(k, 10), ovr[k] >>> 0]); }
auxFinal.push([0, 0]);

var argc = argv.length;
var envc = envParts.length;
var hdrBytes = 4 + (argc + 1) * 4 + (envc + 1) * 4 + auxFinal.length * 8;
var sp = align8(strBase - hdrBytes);
if (sp < stackBase + 0x1000) die('stack overflow layout');
var stackEnd = cur;
var stackBuf = new Buffer(stackEnd - sp);
stackBuf.fill(0);
var pos = 0;
stackBuf.writeUInt32LE(argc, pos); pos += 4;
for (i = 0; i < argvParts.length; i++) { stackBuf.writeUInt32LE(argvParts[i].addr >>> 0, pos); pos += 4; }
stackBuf.writeUInt32LE(0, pos); pos += 4;
for (i = 0; i < envParts.length; i++) { stackBuf.writeUInt32LE(envParts[i].addr >>> 0, pos); pos += 4; }
stackBuf.writeUInt32LE(0, pos); pos += 4;
for (i = 0; i < auxFinal.length; i++) {
  stackBuf.writeUInt32LE(auxFinal[i][0] >>> 0, pos); pos += 4;
  stackBuf.writeUInt32LE(auxFinal[i][1] >>> 0, pos); pos += 4;
}
for (i = 0; i < strParts.length; i++) {
  var part = strParts[i];
  var toff = part.addr - sp;
  part.buf.copy(stackBuf, toff);
}
pwriteExact(sp, stackBuf);
log('LOADER stack sp=0x' + sp.toString(16) + ' end=0x' + stackEnd.toString(16) + ' argc=' + argc + ' envc=' + envc + ' auxv=' + auxFinal.length + ' bytes=' + stackBuf.length);

log('LOADER jump entry=0x' + e_entry.toString(16) + ' sp=0x' + sp.toString(16));
sys(MARKER + 1, e_entry, sp, 0, 0, 0, 0);
log('LOADER_ERR returned from entry');
