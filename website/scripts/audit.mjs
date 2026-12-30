// Fails the build on any npm advisory at moderate severity or above, except the
// ones listed below — and only for as long as those stay genuinely unfixable.
//
// `npm audit --audit-level=moderate` was the gate here before. It went red when
// a transitive dependency picked up an advisory with no published fix, and
// because the audit runs before the build in the Docs workflow, every
// documentation deploy stopped with it. That is the failure mode this script
// exists to prevent: a gate nobody can turn green is a gate that quietly blocks
// everything downstream of it, and after a while nobody reads it either.
//
// So each exception carries the advisory it covers and the reason, and is
// re-validated on every run. If npm starts reporting a fix for an accepted
// package, or the advisory disappears, this fails and tells you to pin it and
// delete the entry. An exception that cannot expire is how the drift starts.
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {basename} from 'node:path';
import {pathToFileURL} from 'node:url';

// Accepted advisories. Add an entry ONLY when npm reports no fix available:
// anything else has a version to pin in package.json's "overrides".
const ACCEPTED = [
  {
    package: 'html-minifier-terser',
    advisories: [
      'GHSA-rhj3-8v7v-9x9v',
      'GHSA-8hjf-fpv2-qp3w',
      'GHSA-64vc-xmc6-68xc',
      'GHSA-w94h-pxwq-2r67',
      'GHSA-8qm5-hj8f-2jcg',
      'GHSA-fqqw-8w82-9whr',
      'GHSA-xj2w-hgmw-33h3',
      'GHSA-xwg2-h89f-j6f4',
    ],
    reason:
      'No patched release exists: all eight advisories (published 2026-12-30) cover html-minifier-terser ' +
      '<= 8.0.0 with no first patched version, and 8.0.0 is the latest published. It is build-time-only docs ' +
      'tooling, pulled in by @docusaurus/core (its bundler and html-webpack-plugin) to minify the pages the ' +
      'build itself renders; it is not in ' +
      'the pairmux binary and does not run in a visitor\'s browser. The advisories are about minifying ' +
      "markup or templates an attacker wrote (XSS, template injection, slow input); the only input here is " +
      "this repo's own documentation.",
  },
];

const MIN_SEVERITY = 'moderate';
const RANK = {info: 0, low: 1, moderate: 2, high: 3, critical: 4};

export function runAudit(exec = execFileSync) {
  // Use the same npm as `npm run audit`, including Windows where npm is a .cmd shim.
  const cli = process.env.npm_execpath;
  const useNode = cli && basename(cli) === 'npm-cli.js';
  const args = ['audit', '--json'];
  let stdout;
  try {
    stdout = exec(useNode ? process.execPath : 'npm', useNode ? [cli, ...args] : args, {encoding: 'utf8'});
  } catch (error) {
    // Exit 1 also means findings. Never interpret a signal or spawn failure as a report.
    if (error.status !== 1 || !error.stdout || error.signal) throw error;
    stdout = error.stdout;
  }
  return JSON.parse(stdout);
}

// Whether npm's `fixAvailable` for an accepted package is a real fix. `true`
// is. An object names a package to install instead, and counts only when that
// is not a downgrade of what is installed. npm sometimes proposes a downgrade
// that resolves nothing: for GHSA-fc5q-39xc-vjpf it suggested
// @docusaurus/preset-classic 3.6.3 or 3.8.0 in place of the installed 3.10.2,
// on some runs only (most runs said `false`), even though those trees still
// resolve picomatch 2.x inside the affected `<= 4.0.7`. Treating that as a fix
// would make the exception fail at random. Anything we cannot parse or compare
// counts as a fix, so the gate fails closed.
const SEMVER = /^(\d+)\.(\d+)\.(\d+)$/;
function installedVersion(name) {
  try {
    return JSON.parse(readFileSync(new URL(`../node_modules/${name}/package.json`, import.meta.url), 'utf8')).version;
  } catch {
    return undefined;
  }
}
function isRealFix(fixAvailable, installed = installedVersion) {
  if (fixAvailable === false) return false;
  if (!fixAvailable || typeof fixAvailable !== 'object' || !fixAvailable.name) return true;
  const proposed = SEMVER.exec(fixAvailable.version ?? '');
  const current = SEMVER.exec(installed(fixAvailable.name) ?? '');
  if (!proposed || !current) return true;
  for (let i = 1; i <= 3; i++) {
    const diff = Number(proposed[i]) - Number(current[i]);
    if (diff !== 0) return diff > 0;
  }
  return true;
}

function key(name, id) {
  return JSON.stringify([name, id]);
}

function rootAdvisories(report) {
  const packages = report?.vulnerabilities;
  const summary = report?.metadata?.vulnerabilities;
  if (report?.error || report?.auditReportVersion !== 2 || !packages ||
      typeof packages !== 'object' || Array.isArray(packages) ||
      summary?.total !== Object.keys(packages).length) {
    throw new Error('npm audit did not return a complete v2 report');
  }

  // npm reports affected dependents as strings. Only the root objects identify advisories.
  const counts = {info: 0, low: 0, moderate: 0, high: 0, critical: 0};
  const roots = new Map();
  const resolved = new Set();
  for (const [name, entry] of Object.entries(packages)) {
    if (!Array.isArray(entry?.via) || !entry.via.length || !Object.hasOwn(counts, entry.severity)) {
      throw new Error('Incomplete npm audit entry');
    }
    counts[entry.severity]++;
    for (const via of entry.via) {
      if (typeof via === 'string' && Object.hasOwn(packages, via)) continue;
      if (!via?.name || !Object.hasOwn(RANK, via.severity)) throw new Error('Invalid npm advisory');
      resolved.add(name);
      if (RANK[via.severity] < RANK[MIN_SEVERITY]) continue;
      const id = via.url?.split('/').pop() || via.title;
      if (!id) throw new Error('Missing advisory identifier');
      roots.set(key(via.name, id), {
        id, package: via.name, title: via.title, severity: via.severity, url: via.url,
        fixAvailable: packages[via.name]?.fixAvailable ?? true,
      });
    }
  }
  if (Object.keys(counts).some(level => counts[level] !== summary[level])) {
    throw new Error('Inconsistent npm audit summary');
  }
  // Every chain of dependent names must eventually reach a real advisory.
  let size;
  do {
    size = resolved.size;
    for (const [name, entry] of Object.entries(packages)) {
      if (entry.via.some(parent => resolved.has(parent))) resolved.add(name);
    }
  } while (resolved.size > size);
  if (resolved.size !== summary.total) throw new Error('Unresolved dependency chain in npm audit');
  if (!roots.size && (summary.moderate || summary.high || summary.critical)) {
    throw new Error('npm reported blocking findings without root advisories');
  }
  return roots;
}

export function evaluate(report, exceptions, installed = installedVersion) {
  const roots = rootAdvisories(report);
  const accepted = new Map();
  const stale = [];
  for (const entry of exceptions) {
    for (const id of entry.advisories) {
      const identifier = key(entry.package, id);
      if (roots.has(identifier)) accepted.set(identifier, entry);
      else stale.push({entry, id});
    }
  }
  const blocking = [];
  const allowed = [];
  for (const [identifier, root] of roots) {
    const exception = accepted.get(identifier);
    if (!exception) {
      blocking.push(root);
    } else if (isRealFix(root.fixAvailable, installed)) {
      blocking.push({...root, note: 'a fix is now available — pin it and delete the exception'});
    } else {
      allowed.push({root, exception});
    }
  }
  return {blocking, allowed, stale};
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const {blocking, allowed, stale} = evaluate(runAudit(), ACCEPTED);

  for (const {root, exception} of allowed) {
    console.log(`accepted  ${root.severity.padEnd(8)} ${root.package}  ${root.id}`);
    console.log(`          ${exception.reason}`);
  }
  for (const {entry, id} of stale) {
    console.error(`stale exception: ${entry.package} ${id} is no longer reported — delete it from scripts/audit.mjs`);
  }
  for (const root of blocking) {
    console.error(`BLOCKING  ${root.severity.padEnd(8)} ${root.package}  ${root.title}`);
    console.error(`          ${root.url}`);
    if (root.note) console.error(`          ${root.note}`);
  }
  if (blocking.length || stale.length) {
    console.error(
      `\n${blocking.length} blocking advisory/advisories, ${stale.length} stale exception(s).\n` +
        'Pin a fixed version in package.json "overrides", or add a justified exception to scripts/audit.mjs.',
    );
    process.exitCode = 1;
  } else {
    console.log(`no blocking advisories at ${MIN_SEVERITY} or above (${allowed.length} accepted)`);
  }
}
