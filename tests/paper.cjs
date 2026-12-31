// Synthetic, text-based paper with a real vector chart. No downloaded PDF,
// account settings or live providers are needed for these checks.
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { changeLanguage, runModelBrowser } = require('./harness.cjs');

const sections = [
  ['1 Introduction', 'We expect faster decoding and higher accuracy. See Figure 1.'],
  ['2 Methods', 'We freeze the backbone and vary the decoder.'],
  ['3 Results', 'Figure 1. Accuracy rises by 12% on the test set.'],
  ['4 Limitations', 'Only one dataset was tested.'],
  ['5 Conclusion', 'The smaller decoder improves both metrics.'],
];

function paperPDF(dir) {
  const pages = sections.map((_, i) => 4 + 2 * i + ' 0 R');
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [' + pages.join(' ') + '] /Count ' + pages.length +
      ' /MediaBox [0 0 420 560] /Resources << /Font << /F 3 0 R >> >> >>',
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
  ];
  for (const [title, text] of sections) {
    const chart = title === '3 Results';
    let stream = 'BT /F 16 Tf 30 510 Td (' + title + ') Tj ET\n';
    stream += 'BT /F 11 Tf 30 ' + (chart ? 140 : 474) + ' Td (' + text + ') Tj ET\n';
    if (chart) stream += '1 0 0 rg 140 200 50 45 re f 0 0 1 rg 230 200 50 70 re f\n';
    objects.push('<< /Type /Page /Parent 2 0 R /Contents ' + (objects.length + 2) + ' 0 R >>',
      '<< /Length ' + stream.length + ' >>\nstream\n' + stream + 'endstream');
  }
  // ASCII only. Offsets refer to the bytes at the beginning of each object.
  let pdf = '%PDF-1.4\n';
  let xref = 'xref\n0 ' + (objects.length + 1) + '\n0000000000 65535 f \n';
  for (const [i, object] of objects.entries()) {
    xref += String(pdf.length).padStart(10, '0') + ' 00000 n \n';
    pdf += i + 1 + ' 0 obj\n' + object + '\nendobj\n';
  }
  const file = path.join(dir, 'study.pdf');
  fs.writeFileSync(file, pdf + xref + 'trailer\n<< /Root 1 0 R /Size ' +
    (objects.length + 1) + ' >>\nstartxref\n' + pdf.length + '\n%%EOF\n');
  return file;
}

function markdown(dir, chapters) {
  const file = path.join(dir, 'study.md');
  fs.writeFileSync(file, chapters.map(([title, text]) => '## ' + title + '\n' + text).join('\n\n'));
  return file;
}
const paperMarkdown = dir => markdown(dir, sections);

const evidence = 'Both metrics improve in the same trial.';
function reply(items, n, system) {
  if (system.startsWith('FIGURE.')) return { answer: 'The blue bar is taller. <i data-probe>Chart</i>' };
  const link = (role, match, note) => ({ role, id: items.find(i => i.evidence.includes(match))?.id, note });
  const links = [
    link('claim', 'faster decoding', 'A smaller model may speed up decoding.'),
    link('method', 'freeze the backbone', 'Only the decoder varies.'),
    link('evidence', 'Accuracy rises', evidence),
    link('limit', 'one dataset', 'There is no cross-dataset evaluation.'),
  ];
  // Keep disjoint primary groups. Both claims cite the same experiment.
  const topics = ['Speed', 'Accuracy'].map((title, i) => ({
    title, impact: 'Interpret the results within the evaluated setting.',
    ids: items.filter((_, j) => j % 2 === i).map(item => item.id), links,
  }));
  if (!system.startsWith('TREE.')) return topics;
  const groups = items.map(({ id }) => ({
    ids: [id], title: 'Section ' + id, impact: 'One part of the study.', links: links.filter(l => l.id === id),
  }));
  return { groups, topics };
}

async function summarize(page, mock, mode) {
  await page.locator('#patch .read-line').first().waitFor();
  if (page.viewportSize().width <= 880) await page.click('#ai-toggle');
  await page.locator('#ai-setup').waitFor();
  assert.equal(await page.locator('#ai-paper').count(), 0);
  mock.count(0);
  await page.click(mode === 'quick' ? '#ai-demand' : '#ai-' + mode);
  await mock.configure();
  const [start] = await Promise.all([page.waitForRequest('**/api/ai/start'), page.click('#ai-generate')]);
  assert.equal(start.postDataJSON().paper, true);
  if (mode !== 'quick') {
    await page.locator('#full-run').waitFor();
    mock.count(0);
    await page.click('#full-run');
  }
  const topics = page.locator('.topic');
  await topics.first().waitFor();
  assert.equal(await topics.count(), 2);
  mock.count(1);
  assert.match(mock.calls[0].system, /evidence/);
  assert.doesNotMatch(mock.calls[0].body, /data:image|image_url|%PDF-/);
  let shared;
  for (const topic of [topics.last(), topics.first()]) {
    await topic.locator('.paper-toggle').click();
    const ref = topic.locator('.paper-link[data-role="evidence"]').filter({ hasText: evidence });
    await ref.waitFor();
    const place = await ref.locator('.paper-place').textContent();
    assert.match(place, /Results/);
    if (shared) assert.equal(place, shared);
    shared = place;
    for (const role of ['claim', 'method', 'limit']) {
      assert.ok(await topic.locator('.paper-link[data-role="' + role + '"] .paper-source').count());
    }
  }
  mock.count(1);
  return topics.first();
}

function available(tool) {
  return spawnSync(tool, ['-v'], { windowsHide: true, timeout: 5000 }).status === 0;
}

const options = { git: false, args: (_, file) => [file], cacheHome: true };
test('ordinary documents stay in reading mode across panel, method and language changes', () => {
  const guide = dir => markdown(dir, [
    ['Installation', 'Download the portable build.'],
    ['Usage', 'Open a working directory to review the changes.'],
  ]);
  const outline = items => items.map(({ id, label }) => ({ title: label, impact: 'Usage guidance.', ids: [id] }));
  return runModelBrowser(guide, outline, async (page, _, mock) => {
    await page.click('#ai-smart');
    await page.click('#ai-close');
    await page.click('#ai-toggle');
    await changeLanguage(page, 'zh');
    await page.locator('#ai-setup').waitFor();
    assert.equal(await page.locator('#ai-paper').count(), 0);
    mock.count(0);
    await mock.configure();
    await page.click('#ai-demand');
    const [request] = await Promise.all([page.waitForRequest('**/api/ai/start'), page.click('#ai-generate')]);
    assert.equal(request.postDataJSON().paper, false);
    await page.locator('.topic').first().waitFor();
    assert.equal(await page.locator('.paper-toggle').count(), 0);
    mock.count(1);
    assert.doesNotMatch(mock.calls[0].system, /"links"/);
  }, options);
});

test('startup uses detected claims even if an older tab opted out of paper mode',
  { skip: process.platform !== 'win32' }, () =>
    runModelBrowser(paperMarkdown, reply, async (page, _, mock) => {
      const { files } = await (await page.initialFiles).json();
      await page.evaluate(rev => sessionStorage.setItem('paper-' + rev, 'no'), files[0].revision);
      await page.locator('#ai-save-profile').waitFor();
      await mock.configure();
      await page.click('#ai-save-profile');
      await page.locator('#ai-delete-profile').waitFor();
      mock.count(0);
      const [start] = await Promise.all([page.waitForRequest('**/api/ai/start'), page.reload()]);
      const request = start.postDataJSON();
      assert.ok(request.startup && request.paper && request.twoLevels);
      await page.locator('.paper-toggle').first().waitFor();
      await page.locator('.topic-subitem').first().waitFor();
      assert.equal(await page.locator('#ai-paper').count(), 0);
      mock.count(1);
    }, { ...options, beforeOpen(page) {
      page.initialFiles = page.waitForResponse('**/api/files?mode=all&force=1&initial=1');
    } }));

test('automatic paper detection restores claims only for the matching language',
  { skip: process.platform !== 'win32' }, () =>
    runModelBrowser(paperMarkdown, reply, async (page, _, mock) => {
      await mock.saveManualProfile();
      await page.check('#ai-persist');
      await page.click('#ai-demand');
      await page.click('#ai-generate');
      await page.locator('.paper-toggle').first().waitFor();
      mock.count(1);

      const restore = async (action, lang, cached) => {
        const [response] = await Promise.all([page.waitForResponse('**/api/ai/restore'), action()]);
        const request = response.request().postDataJSON();
        assert.equal(request.paper, true);
        assert.equal(request.lang, lang);
        assert.equal((await response.json()).cached, cached);
        if (cached) await page.locator('.paper-toggle').first().waitFor();
        else await page.locator('#ai-setup:not([aria-busy])').waitFor();
        assert.equal(await page.locator('#ai-paper').count(), 0);
        mock.count(1);
      };
      await restore(() => page.reload(), 'en', true);
      await restore(() => changeLanguage(page, 'zh'), 'zh', false);
      assert.equal(await page.locator('.topic').count(), 0);
      await restore(() => changeLanguage(page, 'en'), 'en', true);
    }, options));

const hasPDF = available('pdftotext') && (available('pdftocairo') || available('pdftoppm'));
test('paper links open original PDF pages, preview locally and send only the confirmed chart crop',
  { skip: !hasPDF && 'Requires pdftotext and a Poppler page renderer' }, () =>
    runModelBrowser(paperPDF, reply, async (page, _, mock) => {
      // Browsing original pages works without AI. Page numbers are physical,
      // unrelated to the pagination of the text excerpt panel.
      await page.click('#pdf-open');
      await page.locator('#pdf-sheet').waitFor();
      assert.ok(!await page.isVisible('#pdf-read') || await page.isDisabled('#pdf-read'));
      await page.click('#pdf-next');
      await page.waitForFunction(() => document.querySelector('#pdf-page').value === '2');
      await page.click('#pdf-close');
      mock.count(0);

      const topic = await summarize(page, mock, 'smart');
      assert.match(mock.calls[0].system, /^SMART\./);
      await topic.locator('.paper-link[data-role="evidence"] .paper-source').first().click();
      await page.locator('#patch .pointed').filter({ hasText: /3 Results|Accuracy rises/ }).waitFor();
      const graph = topic.locator('.paper-link[data-role="figure"]').filter({ hasText: 'Accuracy rises' });
      await graph.first().locator('.paper-pdf').click();
      await page.locator('#pdf-sheet .pdf-mark').first().waitFor();
      assert.equal(await page.inputValue('#pdf-page'), '3');
      const summaryUsage = await page.textContent('#ai-usage');
      await page.click('#pdf-read');
      const preview = page.locator('#figure-preview');
      await preview.waitFor();
      const crop = page.locator('#figure-crop');
      const width = await crop.evaluate(el => el.getBoundingClientRect().width);
      await crop.press('Shift+ArrowLeft');
      assert.ok(await crop.evaluate(el => el.getBoundingClientRect().width) < width);
      await page.fill('#figure-model', 'local-vision');
      await page.fill('#figure-context', 'x'.repeat(601));
      assert.ok(await page.isDisabled('#figure-send'));
      await page.fill('#figure-context', 'Compare the bars. token=private-marker');
      mock.count(1);
      await page.click('#figure-send');
      await page.locator('#figure-answer').filter({ hasText: 'The blue bar' }).waitFor();
      assert.equal(await page.locator('[data-probe]').count(), 0);
      mock.count(2);
      const figure = mock.calls[1];
      assert.match(figure.system, /^FIGURE\./);
      assert.deepEqual(figure.input.map(part => part.type), ['text', 'image_url']);
      assert.equal(figure.input[0].text, 'Compare the bars. token=[REDACTED]');
      assert.doesNotMatch(figure.body, /%PDF-|backbone|one dataset|study\.pdf/);
      // Verify the rendered pixels after server re-encoding, not merely the
      // format of the API request. The crop contains both colored bars.
      const sent = figure.input[1].image_url.url;
      assert.match(sent, /^data:image\/png;base64,/);
      assert.ok(await preview.evaluate(async (el, src) => {
        const img = new Image();
        img.src = src;
        await img.decode();
        if (img.width !== el.width || img.height !== el.height || Math.max(img.width, img.height) > 1280) return false;
        const copy = document.createElement('canvas');
        copy.width = img.width;
        copy.height = img.height;
        copy.getContext('2d').drawImage(img, 0, 0);
        const pixels = canvas => canvas.getContext('2d').getImageData(0, 0, img.width, img.height).data;
        const a = pixels(el), b = pixels(copy);
        let red = 0, blue = 0;
        for (let i = 0; i < b.length; i += 4) {
          if (b[i] > 240 && b[i + 2] < 10) red++;
          if (b[i + 2] > 240 && b[i] < 10) blue++;
        }
        return red > 100 && blue > 100 && a.every((v, i) => v === b[i]);
      }, sent), 'the model must receive exactly the previewed chart');
      const usage = page.locator('#figure-usage');
      assert.match(await usage.textContent(), /124/);
      await page.click('#figure-send');
      await usage.filter({ hasText: /cache/i }).waitFor();
      mock.count(2);
      assert.match(await usage.textContent(), /124/);
      await page.fill('#figure-context', 'What is the unit?');
      await mock.stopDuring(() => page.click('#figure-send'), 1, () => page.click('#figure-stop'));
      const figureUsage = await usage.textContent();
      assert.match(figureUsage, /124/);
      await page.click('#pdf-close');
      assert.equal(await page.textContent('#ai-usage'), summaryUsage);

      // Hiding the topic panel keeps this session and its separate meter.
      await page.click('#ai-close');
      await page.click('#ai-toggle');
      await page.click('#pdf-open');
      await page.click('#pdf-read');
      assert.equal(await usage.textContent(), figureUsage);
      mock.count(3);
      await page.click('#pdf-close');
    }, options));

for (const mode of ['quick', 'full']) {
  test(mode + ' paper references remain readable on narrow screens without PDF controls', () =>
    runModelBrowser(paperMarkdown, reply, async (page, _, mock) => {
      const topic = await summarize(page, mock, mode);
      assert.equal(await page.isVisible('#pdf-open'), false);
      assert.equal(await topic.locator('.paper-pdf').count(), 0);
      assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth));
      await topic.locator('.paper-link[data-role="evidence"] .paper-source').first().click();
      await page.locator('#ai-lines .pointed').filter({ hasText: /3 Results|Accuracy rises/ }).waitFor();
      mock.count(1);
    }, { ...options, locale: 'zh-CN', viewport: { width: 390, height: 844 } }));
}
