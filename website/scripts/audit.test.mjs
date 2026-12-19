import assert from 'node:assert/strict';
import {test} from 'node:test';
import {evaluate, runAudit} from './audit.mjs';

const root = {name: 'parser', severity: 'moderate', title: 'Parser', url: 'https://example.invalid/id'};
const exception = {package: 'parser', advisories: ['id'], reason: 'No published fix'};
function report(vulnerabilities = {}) {
  const total = Object.keys(vulnerabilities).length;
  const counts = {total, info: 0, low: 0, moderate: 0, high: 0, critical: 0};
  for (const entry of Object.values(vulnerabilities)) {
    entry.severity ??= 'moderate';
    counts[entry.severity]++;
  }
  return {auditReportVersion: 2, vulnerabilities, metadata: {vulnerabilities: counts}};
}
function finding(fixAvailable = false) {
  return report({parser: {via: [root], fixAvailable}, parent: {via: ['parser']}});
}
function failed(output, status = 1) {
  return () => { throw Object.assign(new Error('npm failed'), {status, stdout: JSON.stringify(output)}); };
}

test('a successful empty v2 audit passes; low severity does not block', () => {
  assert.deepEqual(evaluate(report(), []), {blocking: [], allowed: [], stale: []});
  const low = report({parser: {severity: 'low', via: [{...root, severity: 'low'}]}});
  assert.deepEqual(evaluate(low, []).blocking, []);
});

test('a registry error on stdout is not a clean report', () => {
  const error = runAudit(failed({error: {code: 'EAI_AGAIN'}}));
  assert.throws(() => evaluate(error, []), /complete v2/);
  assert.throws(() => runAudit(failed(report(), 2)), /npm failed/);
  assert.throws(() => runAudit(() => 'not JSON'), SyntaxError);
});

test('reject incomplete data and unknown severity', () => {
  for (const invalid of [null, {}, {...report(), error: {}}, {...finding(), vulnerabilities: {}},
    report([]), report({parent: {via: ['absent']}}), report({parser: {via: []}}),
    report({parent: {via: ['parent']}}), {...report(), metadata: {vulnerabilities: {total: 0}}},
    report({parser: {via: [{...root, severity: 'new'}]}})]) {
    assert.throws(() => evaluate(invalid, []));
  }
});

test('npm exit 1 with a real report blocks once per root, not once per dependent', () => {
  const result = evaluate(runAudit(failed(finding())), []);
  assert.deepEqual(result.blocking.map(item => item.id), ['id']);
});

test('a reviewed exception is specific to an advisory and package and expires', () => {
  assert.equal(evaluate(finding(), [exception]).allowed.length, 1);
  assert.equal(evaluate(finding(true), [exception]).blocking.length, 1);
  assert.equal(evaluate(report(), [exception]).stale.length, 1);
  const wrong = evaluate(finding(), [{...exception, package: 'different'}]);
  assert.equal(wrong.blocking.length, 1);
  assert.equal(wrong.stale.length, 1);
});

test('the same advisory id cannot confer an exception on a different package', () => {
  const a = {parser: {via: [root], fixAvailable: false}};
  const b = {other: {via: [{...root, name: 'other'}], fixAvailable: false}};
  for (const entries of [{...a, ...b}, {...b, ...a}]) {
    const result = evaluate(report(entries), [exception]);
    assert.deepEqual(result.blocking.map(item => item.package), ['other']);
    assert.equal(result.allowed.length, 1);
  }
});

test('a spawn failure or interrupted audit cannot pass', () => {
  for (const details of [{code: 'ENOENT'}, {signal: 'SIGTERM', status: 1}]) {
    const error = Object.assign(new Error('failed'), details, {stdout: JSON.stringify(report())});
    assert.throws(() => runAudit(() => { throw error; }), /failed/);
  }
  for (const malformed of [0, '', null]) assert.equal(evaluate(finding(malformed), [exception]).blocking.length, 1);
});

test('only a verifiable downgrade remains eligible for an exception', () => {
  const check = version => evaluate(finding({name: 'parent', version}), [exception], () => '3.1.0');
  assert.equal(check('3.0.1').allowed.length, 1);
  for (const v of ['3.1.0', '3.1.1', 'unknown']) assert.equal(check(v).blocking.length, 1);
});
