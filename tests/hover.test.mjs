import test from 'node:test';
import assert from 'node:assert/strict';
import { HoverLinks, targetFor } from '../web/hover.mjs';

test('link topics to the active file, falling back to their representative', () => {
  const node = {
    path: 'main.js', paths: ['init.js', 'main.js', 'types.js'],
    ranges: [null, [[4, 6, 2, 4]], [[0, 0, 12, 16]]],
  };
  const active = targetFor(node, 'types.js');
  assert.equal(active.file, 2);
  assert.equal(active.path, 'types.js');
  assert.equal(active.line.new, 12);
  assert.ok(active.matches('add', 12));
  assert.ok(!active.matches('del', 12));

  const fallback = targetFor(node, 'other.js');
  assert.equal(fallback.path, node.path);
  assert.equal(fallback.file, 1);
  assert.ok(fallback.matches('del', 6));
  assert.ok(!fallback.matches('add', 6));

  for (const whole of [targetFor(node, 'init.js'), targetFor({ path: 'page.js' })]) {
    assert.equal(whole.file, 0);
    assert.ok(!whole.line);
    assert.ok(whole.matches('add', 1));
    assert.ok(whole.matches('del', 5000));
    assert.ok(!whole.matches('context', 1));
    assert.ok(!whole.matches('gap', 0));
  }
});

test('check each side of disjoint, one-sided and continued changes separately', () => {
  const path = 'policy.js';
  const { matches, line } = targetFor({ path, ranges: [[
    [4, 5, 0, 0], [0, 0, 5, 7], [19, 19, 20, 20], [0, 0, 20, 21], [25, 27, 0, 0],
  ]] }, path);
  assert.equal(line.old, 4);
  for (let i = 0; i < 30; i++) {
    assert.equal(matches('del', i), [4, 5, 19, 25, 26, 27].includes(i));
    assert.equal(matches('add', i), [5, 6, 7, 20, 21].includes(i));
  }
});

test('resolve a whole-file topic even if its file is far down the list', () => {
  const paths = Array.from({ length: 120 }, (_, i) => i + '.js');
  const target = targetFor({ path: paths[0], paths }, '119.js');
  assert.equal(target.file, 119);
  assert.equal(target.path, '119.js');
  assert.ok(target.matches('add', 1225));
});

test('a redraw preserves the hovered topic, leaving the tree cancels the local preview', async () => {
  const show = [];
  const patch = { querySelectorAll: () => [] };
  const row = () => ({ classList: { toggle(_, linked) { this.linked = linked; } } });
  let rows = [row(), row()];
  const content = { querySelectorAll: () => rows };
  let ready;
  const preview = new Promise(resolve => { ready = resolve; });
  const links = new HoverLinks(patch, content, (target, signal) => {
    show.push(target.path);
    ready(signal);
  });
  const groups = [{ path: 'a.js' }, { path: 'b.js' }];
  links.render(groups);
  rows[0].onpointerenter({ pointerType: 'touch' });
  assert.equal(rows[0].classList.linked, false);
  rows[0].onpointerenter({ pointerType: 'mouse' });
  rows[0].onpointerleave();
  rows[1].onpointerenter({ pointerType: 'mouse' });
  rows = [row(), row()];
  links.render(groups);
  assert.equal(rows[1].classList.linked, true);
  const signal = await preview;
  assert.deepEqual(show, ['b.js']);
  links.render(null);
  assert.ok(signal.aborted);
  assert.equal(rows[1].classList.linked, false);
});
