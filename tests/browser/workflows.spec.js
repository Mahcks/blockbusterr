import { expect, test } from './fixtures.js';

const jobs = [
  { id: 'browser-one', name: 'Browser One', type: 'trending', source: 'tmdb', media: 'movie', limit: 20, enabled: true, rule_set_id: 'default-movies' },
  { id: 'browser-two', name: 'Browser Two', type: 'popular', source: 'tmdb', media: 'movie', limit: 20, enabled: true, rule_set_id: 'default-movies' },
];

test.beforeEach(async ({ request }) => {
  const current = await request.get('/v1/jobs/list');
  expect(current.ok()).toBeTruthy();
  const existing = new Set((await current.json()).map((job) => job.id));
  for (const job of jobs) {
    const response = existing.has(job.id)
      ? await request.put(`/v1/jobs/${job.id}`, { data: job })
      : await request.post('/v1/jobs', { data: job });
    expect(response.ok(), `Could not seed ${job.id}: ${response.status()} ${await response.text()}`).toBeTruthy();
  }
});

test('job edits require an explicit discard and remain isolated', async ({ page }) => {
  const errors = [];
  page.on('console', (message) => { if (message.type() === 'error') errors.push(message.text()); });
  page.on('pageerror', (error) => errors.push(error.message));
  await page.goto('/jobs');

  await page.getByText('Browser One', { exact: true }).click();
  const name = page.locator('#modal-name');
  await name.fill('Unsaved Browser One');
  await expect(page.locator('#job-editor-dirty')).toBeVisible();

  page.once('dialog', async (dialog) => dialog.dismiss());
  await page.getByRole('button', { name: 'Close job editor' }).click();
  await expect(page.locator('#job-modal')).toBeVisible();
  await expect(name).toHaveValue('Unsaved Browser One');

  page.once('dialog', async (dialog) => dialog.accept());
  await page.getByRole('button', { name: 'Close job editor' }).click();
  await expect(page.locator('#job-modal')).toBeHidden();

  await page.getByText('Browser Two', { exact: true }).click();
  await expect(page.locator('#modal-name')).toHaveValue('Browser Two');
  expect(errors).toEqual([]);
});

test('tabs and destructive dialogs are keyboard complete', async ({ page }) => {
  await page.goto('/filters');
  const movie = page.getByRole('tab', { name: 'Movie rules' });
  await movie.focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'Show rules' })).toBeFocused();
  await page.keyboard.press('End');
  await expect(page.getByRole('tab', { name: 'Title exceptions' })).toBeFocused();

  await page.goto('/activity');
  const open = page.getByRole('button', { name: 'Clear Old Logs' });
  await open.click();
  await expect(page.getByRole('dialog', { name: 'Clear activity history' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('#clearLogsModal')).toBeHidden();
  await expect(open).toBeFocused();
});

test('failed job saves preserve the user draft', async ({ page }) => {
  await page.route('**/v1/jobs/browser-one', async (route) => {
    if (route.request().method() === 'PUT') {
      await route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"Test save failure"}' });
    } else {
      await route.continue();
    }
  });
  await page.goto('/jobs');
  await page.getByText('Browser One', { exact: true }).click();
  await page.locator('#modal-name').fill('Draft survives');
  await page.getByRole('button', { name: 'Save Changes' }).click();
  await expect(page.locator('#job-modal')).toBeVisible();
  await expect(page.locator('#modal-name')).toHaveValue('Draft survives');
  await expect(page.getByText('Test save failure')).toBeVisible();
});

test('disabled jobs remain reachable and can be re-enabled', async ({ page, request }) => {
  const disabled = { ...jobs[0], enabled: false };
  expect((await request.put(`/v1/jobs/${disabled.id}`, { data: disabled })).ok()).toBeTruthy();
  await page.goto('/jobs');
  const row = page.locator('.job-row').filter({ hasText: disabled.name });
  await expect(row).toContainText('Disabled');
  await expect(row.locator('[data-action="trigger-job"]')).toHaveCount(0);
  await row.getByText(disabled.name, { exact: true }).click();
  page.once('dialog', (dialog) => dialog.accept());
  await page.getByRole('button', { name: 'Enable Job', exact: true }).click();
  await expect(row.locator('[data-action="trigger-job"]')).toBeVisible();
  await row.getByText(disabled.name, { exact: true }).click();
  page.once('dialog', (dialog) => dialog.accept());
  await page.getByRole('button', { name: 'Disable Job', exact: true }).click();
  await expect(row).toContainText('Disabled');
  await page.reload();
  await row.getByText(disabled.name, { exact: true }).click();
  await expect(page.getByRole('button', { name: 'Enable Job', exact: true })).toBeVisible();
});

test('smart job tuning is isolated between editor sessions', async ({ page }) => {
  const smartJobs = jobs.map((job, index) => ({
    ...job, type: 'smart_popular', base_min_rating: index ? 4 : 8, adjustment_factor: index ? 0 : 1.5,
  }));
  await page.route('**/v1/jobs/list', (route) => route.fulfill({ json: smartJobs }));
  await page.route('**/v1/jobs/types', (route) => route.fulfill({ json: {
    smart_popular: { name: 'Smart Popular', sources: ['tmdb'], supported_media: ['movie'], is_smart_job: true, max_limit: 100 },
  } }));
  await page.route('**/v1/jobs/dynamic/*', (route) => route.fulfill({ json: smartJobs.find((job) => route.request().url().endsWith(`/${job.id}`)) }));
  let saved;
  await page.route('**/v1/jobs/browser-two', (route) => {
    saved = route.request().postDataJSON();
    return route.fulfill({ json: saved });
  });
  await page.goto('/jobs');
  await page.getByText('Browser One', { exact: true }).click();
  await expect(page.locator('#job-modal')).toBeVisible();
  await expect(page.locator('#modal-base-rating')).toHaveValue('8');
  await page.getByRole('button', { name: 'Close job editor' }).click();
  await page.getByText('Browser Two', { exact: true }).click();
  await expect(page.locator('#job-modal')).toBeVisible();
  await expect(page.locator('#modal-base-rating')).toHaveValue('4');
  await expect(page.locator('#modal-adjustment-factor')).toHaveValue('0');
  await page.getByRole('button', { name: 'Save Changes' }).click();
  await expect.poll(() => saved?.base_min_rating).toBe(4);
  expect(saved.adjustment_factor).toBe(0);
});

for (const source of ['tmdb', 'trakt']) {
  test(`first recommendation edit preserves ${source} seed list`, async ({ page }) => {
    const job = { ...jobs[0], type: 'recommendations', recommendation_seeds: [123], recommendation_list: {
      source, list: { kind: 'public_list', owner: 'test-owner', list_id: '456', ordering: 'source' },
    } };
    await page.route('**/v1/jobs/list', (route) => route.fulfill({ json: [job] }));
    await page.route('**/v1/jobs/dynamic/*', (route) => route.fulfill({ json: job }));
    await page.route('**/v1/jobs/types', (route) => route.fulfill({ json: {
      recommendations: { name: 'Recommendations', sources: ['tmdb'], supported_media: ['movie'], max_limit: 100 },
      list: { name: 'List', sources: ['tmdb'] },
    } }));
    let saved;
    await page.route('**/v1/jobs/browser-one', (route) => {
      saved = route.request().postDataJSON();
      return route.fulfill({ json: saved });
    });
    await page.goto('/jobs');
    await page.getByText(job.name, { exact: true }).click();
    await expect(page.locator('#job-modal')).toBeVisible();
    await expect(page.locator('#modal-recommendation-list-source')).toHaveValue(source);
    if (source === 'trakt') await expect(page.locator('#modal-recommendation-list-source option:checked')).toContainText('unavailable');
    await page.getByRole('button', { name: 'Save Changes' }).click();
    await expect.poll(() => saved?.recommendation_list).toEqual(job.recommendation_list);
  });
}

test('title-exception media changes require an explicit discard', async ({ page }) => {
  await page.goto('/filters');
  await page.getByRole('tab', { name: 'Title exceptions' }).click();
  await page.getByLabel('Add allowed title ID').fill('27205');
  await page.locator('[data-chip-field="exceptionsAllow"] button').click();

  page.once('dialog', async (dialog) => dialog.dismiss());
  await page.locator('#exceptions-tab-show').click();
  await expect(page.locator('#exceptions-tab-movie')).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator('[data-chip-list="exceptionsAllow"]')).toContainText('27205');

  page.once('dialog', async (dialog) => dialog.accept());
  await page.locator('#exceptions-tab-show').click();
  await expect(page.locator('#exceptions-tab-show')).toHaveAttribute('aria-selected', 'true');
});

test('CSV cells neutralize spreadsheet formulas and follow RFC 4180 quoting', async ({ page }) => {
  await page.goto('/activity');
  const values = await page.evaluate(() => [
    window.encodeCSVCell('=1+1'),
    window.encodeCSVCell('plain'),
    window.encodeCSVCell('a,b'),
    window.encodeCSVCell('say "hi"'),
    window.encodeCSVCell('line\nbreak'),
  ]);
  expect(values).toEqual(["'=1+1", 'plain', '"a,b"', '"say ""hi"""', '"line\nbreak"']);
});

test('a custom job opens on a job type that can be created', async ({ page }) => {
  await page.goto('/jobs');
  await page.getByRole('button', { name: 'New job' }).click();
  await page.locator('#tab-custom').click();

  const type = page.locator('#custom-type');
  await expect(type.locator('option:checked')).not.toContainText('unavailable');
  await expect(page.locator('#custom-create-button')).toBeEnabled();
  await expect(page.locator('#custom-source')).not.toHaveValue('');
  // Types without a source come after every usable one.
  const labels = await type.locator('option').allTextContents();
  const firstUnavailable = labels.findIndex(label => label.includes('unavailable'));
  if (firstUnavailable !== -1) {
    expect(labels.slice(firstUnavailable).every(label => label.includes('unavailable'))).toBe(true);
  }
});

test('Steven Lu is offered for popular movie jobs only', async ({ page }) => {
  const errors = [];
  page.on('console', (message) => { if (message.type() === 'error') errors.push(message.text()); });
  page.on('pageerror', (error) => errors.push(error.message));
  await page.goto('/jobs');

  await page.getByRole('button', { name: 'New job' }).click();
  await page.locator('#tab-custom').click();
  await page.locator('#custom-type').selectOption('popular');
  const source = page.locator('#custom-source');
  await expect(source.locator('option[value="stevenlu"]')).toHaveText('Steven Lu');

  await source.selectOption('stevenlu');
  const media = page.locator('#custom-media');
  await expect(media.locator('option')).toHaveCount(1);
  await expect(media).toHaveValue('movie');
  await expect(page.locator('#custom-source-help')).toContainText('no account needed');

  await source.selectOption('tmdb');
  await expect(media.locator('option')).toHaveCount(2);

  await page.locator('#custom-type').selectOption('trending');
  await expect(source.locator('option[value="stevenlu"]')).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('Add anyway and Block say whether they worked', async ({ page }) => {
  await page.route('**/v1/activity/9001/add-anyway', (route) => route.fulfill({ status: 502, json: { error: 'Failed to add media: Radarr request failed with status 401' } }));
  await page.route('**/v1/activity/9002/block', (route) => route.fulfill({ json: { success: true, message: 'The Matrix has been blocked and will not be added in future runs' } }));
  await page.goto('/activity');
  await page.evaluate(() => {
    const host = document.createElement('div');
    host.innerHTML = '<button type="button" class="add-anyway-btn" hx-post="/v1/activity/9001/add-anyway" hx-swap="none">Add anyway</button>'
      + '<button type="button" class="block-btn" hx-post="/v1/activity/9002/block" hx-swap="none">Block</button>';
    document.body.append(host);
    window.htmx.process(host);
  });
  await page.getByRole('button', { name: 'Add anyway' }).click();
  await expect(page.locator('#notification-container')).toContainText('Radarr request failed with status 401');
  await page.getByRole('button', { name: 'Block', exact: true }).click();
  await expect(page.locator('#notification-container')).toContainText('The Matrix has been blocked');
});

test('the latest version is looked up once and remembered across pages', async ({ page, githubReleases }) => {
  const errors = [];
  page.on('console', (message) => { if (message.type() === 'error') errors.push(message.text()); });
  await page.goto('/jobs');
  await expect(page.locator('footer [data-latest-version]')).toHaveText('v9.9.9');
  await page.goto('/activity');
  await expect(page.locator('footer [data-latest-version]')).toHaveText('v9.9.9');
  expect(githubReleases).toHaveLength(1);
  expect(errors).toEqual([]);
});

test('a failed version lookup keeps the last known version', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('blockbusterr:latestRelease',
    JSON.stringify({ tag_name: 'v1.2.3', checkedAt: Date.now() - 7 * 60 * 60 * 1000 })));
  await page.route('https://api.github.com/**', (route) => route.fulfill({ status: 403, json: { message: 'API rate limit exceeded' } }));
  await page.goto('/jobs');
  await expect(page.locator('footer [data-latest-version]')).toHaveText('v1.2.3');
});

test('dry run is shown on every page and new jobs start in it', async ({ page, request }) => {
  // The browser tests run a development build, so dry run is locked on.
  for (const path of ['/jobs', '/activity', '/filters', '/config']) {
    await page.goto(path);
    await expect(page.locator('[data-dry-run-notice]')).toContainText('Dry run is on for every job');
  }
  await expect(page.locator('#jobs-dry-run')).toBeChecked();
  await expect(page.locator('#jobs-dry-run')).toBeDisabled();

  await page.goto('/jobs');
  await page.getByRole('button', { name: 'New job' }).click();
  await page.locator('[data-action="show-custom-job"]').click();
  await expect(page.locator('#custom-dry-run')).toBeVisible();
  await expect(page.locator('#custom-dry-run')).toBeChecked();

  const trial = { id: 'browser-dry-run', name: 'Browser Dry Run', type: 'trending', source: 'tmdb', media: 'movie', limit: 20, enabled: true, rule_set_id: 'default-movies', dry_run: true };
  expect((await request.post('/v1/jobs', { data: trial })).ok()).toBeTruthy();
  try {
    await page.goto('/jobs');
    const row = page.locator('.job-row').filter({ hasText: trial.name });
    await expect(row).toContainText('Dry run');
    await row.getByText(trial.name, { exact: true }).click();
    await expect(page.locator('#modal-dry-run')).toBeVisible();
    await expect(page.locator('#modal-dry-run')).toBeChecked();
    await expect(page.locator('#modal-run-button')).toHaveText('Dry Run');
  } finally {
    await request.delete(`/v1/jobs/${trial.id}`);
  }
});

test('every main page link fits in the header, phones included', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await page.goto('/jobs');
  const width = await page.evaluate(() => innerWidth);
  for (const name of ['Jobs', 'Rules', 'Activity', 'Settings']) {
    const box = await page.getByRole('navigation', { name: 'Primary navigation' }).getByRole('link', { name, exact: true }).boundingBox();
    expect(box.x + box.width, `${name} is cut off`).toBeLessThanOrEqual(width);
  }
});

test('Activity Entries keep their columns aligned whatever actions a row has', async ({ page }) => {
  await page.goto('/activity');
  // The fixture has no entries, so build two rows with the page's own classes:
  // one with a single action and one with four.
  await page.evaluate(() => {
    const cell = (html) => `<div>${html}</div>`;
    const row = (actions) => `<article class="activity-ledger-row" data-status="requested">
      <div class="activity-poster-cell"><div class="activity-poster"></div></div>
      <div class="min-w-0"><h3>Title</h3></div>
      ${cell('<span class="activity-status activity-status-simulated">would request</span>')}
      ${cell('—')}${cell('Dec 28, 8:01 PM')}
      <div class="activity-row-actions">${actions}</div></article>`;
    const host = document.createElement('div');
    host.className = 'activity-ledger';
    host.innerHTML = row('<a href="#">Details</a>') + row('<a href="#">TMDB</a><a href="#">TVDB</a><button type="button">Block</button><button type="button">Details</button>');
    document.querySelector('main').prepend(host);
  });
  const lefts = await page.locator('.activity-ledger-row').evaluateAll(rows => rows.map(row => [...row.children].map(c => Math.round(c.getBoundingClientRect().left)).join(',')));
  expect(lefts[0]).toBe(lefts[1]);
  if (page.viewportSize().width >= 1024) {
    const badge = page.locator('.activity-ledger-row .activity-status').first();
    expect(await badge.evaluate(b => b.scrollWidth <= b.parentElement.clientWidth)).toBe(true);
  }
});

test('the Jobs setup banner names the first step still to do', async ({ page }) => {
  // The fixture has a TMDB key but no Radarr or Sonarr.
  await page.goto('/jobs');
  const banner = page.locator('[aria-label="Setup status"]');
  await expect(banner).toContainText('Connect delivery');
  await expect(banner.getByRole('link', { name: 'Open Settings' })).toHaveAttribute('href', '/config#connections');
});
