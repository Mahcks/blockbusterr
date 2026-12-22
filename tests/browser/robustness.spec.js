import { expect, test } from '@playwright/test';

const seed = Number(process.env.ROBUSTNESS_SEED || 20260913);
const steps = Number(process.env.ROBUSTNESS_STEPS || 12);
if (!Number.isSafeInteger(seed) || !Number.isInteger(steps) || steps < 4 || steps > 1000) {
  throw new Error('ROBUSTNESS_SEED must be an integer; ROBUSTNESS_STEPS must be 4–1000');
}

test('seeded job edits survive save, discard, failed save and reload', async ({ page, request }, testInfo) => {
  test.setTimeout(Math.max(60_000, steps * 10_000));
  let state = seed >>> 0;
  const random = (max) => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return Math.floor((state / 2 ** 32) * max);
  };
  const actions = [];
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  const id = 'robustness-editor';
  const endpoint = `/v1/jobs/${id}`;
  const restored = await request.post('/config/restore', { multipart: { config: {
    name: 'fixture.yaml', mimeType: 'application/yaml',
    buffer: Buffer.from('version: v2.0.1\ntmdb:\n  api_key: browser-test\njobs:\n  sync_interval: 24h\n  mode: direct\n  list: []\n'),
  } } });
  expect(restored.ok(), await restored.text()).toBeTruthy();
  let saved = { id, name: 'Robustness draft', type: 'trending', source: 'tmdb', media: 'movie', limit: 20, delivery_limit: 0, enabled: false, rule_set_id: 'default-movies', sync_interval: '0 0 1 1 *' };
  expect((await request.post('/v1/jobs', { data: saved })).ok()).toBeTruthy();
  try {
    for (let step = 0; step < steps; step++) {
      // Guarantee each failure/lifecycle action, then vary their order.
      const action = step < 4 ? step : random(4);
      const draft = { ...saved, name: `Draft ${seed} ${step}`, limit: 1 + random(99), delivery_limit: random(5) };
      actions.push({ step, action: ['save', 'discard', 'failed-save', 'reload'][action], draft });
      await test.step(`seed=${seed} step=${step} ${actions.at(-1).action}`, async () => {
        await page.goto('/jobs');
        await page.getByText(saved.name, { exact: true }).click();
        await page.locator('#modal-name').fill(draft.name);
        await page.locator('#modal-limit').fill(String(draft.limit));
        await page.locator('#modal-delivery-limit').fill(String(draft.delivery_limit));
        if (action === 0) {
          await page.getByRole('button', { name: 'Save Changes', exact: true }).click();
          await expect(page.getByText('Job saved successfully!', { exact: true })).toBeVisible();
          await expect(page.locator('#job-editor-dirty')).toBeHidden();
          saved = draft;
        } else if (action === 1) {
          page.once('dialog', (dialog) => dialog.accept());
          await page.getByRole('button', { name: 'Close job editor' }).click();
          await expect(page.locator('#job-modal')).toBeHidden();
        } else if (action === 2) {
          const pattern = `**/v1/jobs/${id}`;
          await page.route(pattern, async (route) => {
            if (route.request().method() === 'PUT') await route.fulfill({ status: 500, json: { error: 'Injected save failure' } });
            else await route.continue();
          });
          await page.getByRole('button', { name: 'Save Changes', exact: true }).click();
          await expect(page.getByText('Injected save failure', { exact: true })).toBeVisible();
          await expect(page.locator('#modal-name')).toHaveValue(draft.name);
          await page.unroute(pattern);
        }
        await page.reload();
        const response = await request.get(`/v1/jobs/dynamic/${id}`);
        expect(response.ok()).toBeTruthy();
        expect(await response.json()).toMatchObject(saved);
        await page.getByText(saved.name, { exact: true }).click();
        await expect(page.locator('#modal-limit')).toHaveValue(String(saved.limit));
        await expect(page.locator('#modal-delivery-limit')).toHaveValue(String(saved.delivery_limit));
        expect(errors).toEqual([]);
      });
    }
  } finally {
    await testInfo.attach('replay.json', { body: JSON.stringify({ seed, steps, actions, errors }, null, 2), contentType: 'application/json' });
    expect((await request.delete(endpoint)).ok()).toBeTruthy();
  }
});
