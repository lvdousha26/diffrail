import assert from 'node:assert/strict';
import test from 'node:test';
import { SummaryTree } from '../web/summary-tree.mjs';

const branch = id => ({ id, expandable: true });
const tokens = { prompt: 30, completion: 8, total: 38 };

// Control the order of replies independently of cancellation. Real providers
// may already have completed a request by the time the tab asks to stop it.
function setup(prefetch = false) {
  const requests = [], invalid = [];
  const usage = { calls: 0, unknown: 0, interrupted: 0, total: 0, prompt: 0, completion: 0 };
  const load = (id, signal, page, cacheOnly) => new Promise((resolve, reject) => {
    requests.push({ id, signal, cacheOnly, resolve, reject });
  });
  const tree = new SummaryTree(load, () => {}, usage, error => invalid.push(error));
  if (prefetch) tree.mode(true);
  assert.equal(requests.length, 0);
  tree.resume();
  return { tree, usage, invalid, requests, ids: () => requests.map(r => r.id) };
}

test('on demand loads only visited branches and reuses both local and server cache', async () => {
  const { tree, requests, usage, ids } = setup();
  const a = branch('a');
  await requests[0].resolve({ groups: [a, branch('b')], usage: tokens });
  assert.deepEqual(ids(), ['root']);
  tree.visit(a);
  await requests[1].resolve({ groups: [branch('c')], cached: true });
  tree.back();
  tree.visit(a);
  assert.equal(tree.current.groups[0].id, 'c');
  assert.deepEqual(ids(), ['root', 'a']);
  assert.deepEqual(usage, { ...tokens, calls: 1, unknown: 0, interrupted: 0 });
});

test('generating a restored branch never authorizes its siblings', async () => {
  const { tree, requests, ids, usage } = setup(true);
  const a = branch('a'), b = branch('b');
  tree.restored = true;
  await requests[0].resolve({ groups: [a, b], cached: true });
  tree.visit(a);
  assert.equal(requests[1].cacheOnly, true);
  await requests[1].resolve({ miss: true });
  tree.generate();
  assert.equal(requests[2].cacheOnly, false);
  await requests[2].resolve({ groups: [branch('a1')], usage: tokens });
  assert.equal(requests[3].cacheOnly, false);
  await requests[3].resolve({ groups: [branch('a11')], usage: tokens });
  tree.back();
  tree.mode(false);
  tree.mode(true);
  assert.deepEqual(ids(), ['root', 'a', 'a', 'a1']);
  tree.visit(b);
  assert.equal(requests[4].cacheOnly, true);
  await requests[4].resolve({ miss: true });
  assert.equal(b.missing, true);
  assert.equal(usage.calls, 2);
  assert.equal(requests.length, 5);
});

test('a two-level request with missing paper parents never triggers a second automatic call', async () => {
  const { tree, requests, ids } = setup(true);
  const a = branch('a');
  tree.twoLevels = true;
  await requests[0].resolve({ groups: [a, branch('b')], usage: tokens });
  tree.mode(false);
  tree.mode(true);
  assert.deepEqual(ids(), ['root']);
  tree.visit(a);
  assert.deepEqual(ids(), ['root', 'a']);
  await requests[1].resolve({ groups: [branch('a1')] });
  assert.deepEqual(ids(), ['root', 'a', 'a1']);
});

test('prefetch visits expandable siblings sequentially and never follows a grandchild', async () => {
  const { tree, requests, ids } = setup(true);
  const a = branch('a');
  await requests[0].resolve({ groups: [a, { id: 'leaf', expandable: false }, branch('b')] });
  assert.deepEqual(ids(), ['root', 'a']);
  await requests[1].resolve({ groups: [branch('a1')] });
  await requests[2].resolve({ groups: [branch('b1')] });
  assert.deepEqual(ids(), ['root', 'a', 'b']);
  tree.visit(a);
  assert.deepEqual(ids(), ['root', 'a', 'b', 'a1']);
  tree.mode(false);
  assert.ok(requests[3].signal.aborted);
});

test('opening a prefetched branch promotes its request and switching mode preserves it', async () => {
  const { tree, requests, ids } = setup(true);
  const a = branch('a');
  await requests[0].resolve({ groups: [a, branch('b')] });
  assert.ok(tree.background);
  tree.visit(a);
  tree.mode(false);
  assert.equal(tree.background, false);
  assert.equal(requests[1].signal.aborted, false);
  await requests[1].resolve({ groups: [branch('c')] });
  assert.equal(tree.current.groups[0].id, 'c');
  assert.deepEqual(ids(), ['root', 'a']);
});

test('choosing another branch cancels prefetch and ignores its late error', async () => {
  const { tree, requests, invalid, usage, ids } = setup();
  const b = branch('b');
  await requests[0].resolve({ groups: [branch('a'), b] });
  tree.back();
  tree.mode(true);
  tree.visit(b);
  assert.ok(requests[1].signal.aborted);
  await requests[1].reject({ status: 409, requested: true, usage: tokens });
  assert.deepEqual(invalid, []);
  assert.equal(usage.calls, 1);
  await requests[2].resolve({ groups: [branch('b1')] });
  assert.deepEqual(ids(), ['root', 'a', 'b', 'b1']);
  tree.back();
  assert.ok(requests[3].signal.aborted);
  assert.equal(tree.current.id, 'root');
});

test('stop discards queued siblings and late replies even after a new request starts', async () => {
  const { tree, requests, usage, ids } = setup(true);
  const a = branch('a');
  await requests[0].resolve({ groups: [a, branch('b')], usage: tokens });
  tree.stop();
  assert.ok(requests[1].signal.aborted);
  assert.deepEqual(ids(), ['root', 'a']);
  tree.mode(false);
  tree.visit(a);
  await requests[2].resolve({ groups: [branch('fresh')], usage: null });
  await requests[1].resolve({ groups: [branch('late')], usage: tokens });
  assert.equal(tree.current.groups[0].id, 'fresh');
  assert.deepEqual(ids(), ['root', 'a', 'a']);
  assert.deepEqual(usage, { ...tokens, calls: 2, unknown: 1, interrupted: 1 });
});

test('a failed request preserves reported usage and waits for explicit retry', async () => {
  const { tree, requests, usage, ids } = setup(true);
  await requests[0].reject({ status: 502, message: 'invalid groups', requested: true, usage: tokens });
  assert.equal(tree.current.error, 'invalid groups');
  assert.deepEqual(ids(), ['root']);
  tree.resume();
  await requests[1].resolve({ groups: [branch('a'), branch('b')], usage: tokens });
  await requests[2].reject({ status: 422, message: 'no text' });
  assert.equal(tree.current.groups[0].error, 'no text');
  assert.deepEqual(ids(), ['root', 'root', 'a']);
  assert.equal(usage.calls, 2);
  assert.equal(usage.total, 76);
});

test('stale snapshots and expired sessions invalidate the tree without automatic retries', async () => {
  for (const status of [409, 410]) {
    const { requests, invalid, usage } = setup(true);
    await requests[0].reject({ status });
    assert.deepEqual(invalid, [{ status }]);
    assert.equal(requests.length, 1);
    assert.equal(usage.calls, 0);
  }
});
