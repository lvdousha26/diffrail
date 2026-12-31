import test from 'node:test';
import assert from 'node:assert/strict';
import { HoverLinks, targetFor, WheelSteps } from '../web/hover.mjs';

function scrollPort() {
  return {
    addEventListener(type, handler, options) {
      if (type === 'click') assert.ok(options === true || options?.capture, 'record clicks before Source replaces the list');
      this[type] = handler;
    },
    getBoundingClientRect: () => ({ top: 100, bottom: 600, height: 500 }),
  };
}

function topicPane(groups) {
  const scroll = scrollPort();
  const rows = groups.map(() => ({
    querySelector: () => null,
    classList: { toggle(name, active) { this[name] = active; } },
    getBoundingClientRect: () => ({ height: 100 }),
    scrollIntoView() {},
  }));
  const calls = [];
  const links = new HoverLinks({ querySelectorAll: () => [] }, { querySelectorAll: () => rows },
    (target, signal) => calls.push({ target, signal }));
  links.bindScroll(scroll);
  links.select(groups[0].path);
  links.render(groups);
  const event = i => ({ target: {
    closest: selector => selector === '.topic' ? rows[i] : null,
    matches: selector => selector === ':focus-visible',
  } });
  return { links, scroll, rows, calls, event };
}

test('one step per wheel notch or trackpad gesture, including lines and pages', () => {
  const wheel = new WheelSteps();
  let timeStamp = 0;
  const step = (deltaY, deltaMode = 0, delay = 12) =>
    wheel.read({ deltaMode, deltaY, timeStamp: timeStamp += delay });
  assert.deepEqual([step(120), step(120), step(-100), step(-1, 1), step(1, 2)], [1, 1, -1, -1, 1]);
  const swipe = [3, 11, 24, 46, 92, 67, 39, 17, 8, 3, 1];
  assert.equal(swipe.reduce((sum, delta) => sum + step(delta), 0), 1);
  assert.equal(step(56, 0, 200), 1);
  assert.equal(step(-65), -1);
});

test('wheel leaves space to read a tall topic and ignores pointer movement caused by scrolling', () => {
  const calls = [];
  const scroll = scrollPort();
  let bottom = 800;
  const rows = ['one', 'two'].map(() => ({
    querySelector: () => null,
    classList: { toggle() {} },
    scrollIntoView() {},
    getBoundingClientRect: () => ({ top: bottom - 700, bottom, height: 700 }),
  }));
  const links = new HoverLinks({ querySelectorAll: () => [] }, { querySelectorAll: () => rows },
    ({ path }) => calls.push(path));
  links.bindScroll(scroll);
  links.render([{ path: 'a' }, { path: 'b' }]);
  rows[0].onpointerenter({ pointerType: 'mouse' });
  const event = {
    target: { closest: () => null }, deltaY: 120, deltaX: 0, clientX: 123, clientY: 456,
    preventDefault() { this.canceled = true; },
  };
  scroll.wheel(event);
  assert.ok(!event.canceled);
  bottom = 600;
  scroll.wheel(event);
  assert.ok(event.canceled);
  assert.deepEqual(calls, ['b']);
  rows[1].onpointerleave();
  rows[0].onpointerenter({ pointerType: 'mouse' });
  scroll.onpointermove(event);
  assert.equal(links.hover.path, 'b');
  scroll.onpointermove({ ...event, clientX: 165, target: { closest: selector => selector === '.topic' ? rows[0] : null } });
  assert.equal(links.hover.path, 'a');
  scroll.onpointerleave();
  assert.ok(!links.hover);
});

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

test('keyboard focus cancels a pending hover and sets the next wheel step', async () => {
  const groups = ['a.js', 'b.js', 'c.js'].map(path => ({ path }));
  const { links, scroll, rows, calls, event } = topicPane(groups);
  rows[0].onpointerenter({ pointerType: 'mouse' });
  assert.equal(links.hover.node, groups[0]);
  scroll.focusin(event(1));
  assert.equal(links.current, groups[1]);
  await new Promise(resolve => setTimeout(resolve, 200));
  assert.equal(links.current, groups[1]);
  assert.ok(!calls.some(call => call.target.node === groups[0]));
  scroll.wheel({ ...event(0), deltaY: 120, deltaX: 0, preventDefault() {} });
  assert.equal(links.current, groups[2]);
  assert.equal(calls.at(-1).target.node, groups[2]);
});

test('opening the file list never triggers a pending code jump', async () => {
  const groups = [{ path: 'a' }, { path: 'b', paths: ['b', 'c'] }];
  const { links, scroll, rows, calls } = topicPane(groups);
  const button = { closest: selector => selector === '.topic' ? rows[1] : selector.includes('.topic-more') ? button : null };
  rows[1].onpointerenter({ pointerType: 'mouse' });
  scroll.click({ target: button, type: 'click', detail: 1 });
  assert.equal(links.current, groups[1]);
  assert.equal(links.hover, null);
  await new Promise(resolve => setTimeout(resolve, 200));
  assert.equal(calls.length, 0);
  assert.equal(links.path, 'a');
});

test('opening Source before a hover preview preserves the chosen topic within one file', () => {
  const groups = ['A', 'B', 'C'].map(title => ({ title, path: 'rules.js' }));
  const { links, scroll, rows, event } = topicPane(groups);
  assert.equal(links.current, groups[0]);
  // Source replaces the topic list on click, before a row bubble handler can run.
  scroll.click(event(2));
  links.render(null);
  links.render(groups);
  assert.equal(links.current, groups[2]);
  assert.deepEqual(rows.map(row => row.classList.current), [false, false, true]);
});

test('inline children keep their own line while the parent owns wheel steps and invalidation', () => {
  const child = { path: 'detail.js', ranges: [[[0, 0, 15, 19]]] };
  const groups = [{ path: 'first' }, { path: 'second', groups: [child] }, { path: 'third' }];
  const { links, scroll, rows, calls } = topicPane(groups);
  links.enter(targetFor(child), true);
  assert.equal(calls[0].target.line.new, 15);
  assert.deepEqual(rows.map(r => r.classList.linked), [false, true, false]);
  assert.deepEqual(rows.map(r => r.classList.current), [false, true, false]);
  scroll.wheel({ target: { closest: () => null }, deltaY: 120, deltaX: 0, preventDefault() {} });
  assert.equal(calls[1].target.path, 'third');
  links.enter(targetFor(child), true);
  groups[1].outdated = true;
  links.render(groups);
  assert.ok(calls[2].signal.aborted);
  assert.equal(links.hover, null);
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
  const row = () => ({ querySelector: () => null, classList: { toggle(_, linked) { this.linked = linked; } } });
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

test('explicit navigation finishes after the pointer leaves unless the target or tree changes', async () => {
  const requests = [];
  const rows = ['a.js', 'b.js'].map(path => ({ path, querySelector: () => null, classList: { toggle() {} } }));
  const groups = rows.map(({ path }) => ({ path }));
  const patch = { querySelectorAll: selector => {
    assert.equal(selector, '.linked', 'a late reply should not restore hover highlighting');
    return [];
  } };
  const links = new HoverLinks(patch, { querySelectorAll: () => rows }, ({ path }, signal) => {
    links.select(path);
    return new Promise(resolve => requests.push({ resolve, signal }));
  });
  links.render(groups);
  const click = i => {
    rows[i].onclick({ target: { closest: () => ({ dataset: { path: rows[i].path } }) } });
    rows[i].onpointerleave();
    assert.equal(links.hover, null);
    const request = requests.at(-1);
    assert.ok(!request.signal.aborted);
    return request;
  };
  const first = click(0);
  rows[1].onpointerenter({ pointerType: 'mouse' });
  rows[1].onpointerleave();
  assert.ok(!first.signal.aborted, 'crossing another card without stopping must not cancel a click');
  first.resolve();
  await Promise.resolve();
  assert.ok(!first.signal.aborted);

  const replaced = click(0);
  const stale = click(1);
  assert.ok(replaced.signal.aborted);
  groups[1].outdated = true;
  links.render(groups);
  assert.ok(stale.signal.aborted);
  const closed = click(0);
  links.render(null);
  assert.ok(closed.signal.aborted);
  for (const request of requests) request.resolve();
});
