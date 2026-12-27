import { test as base, expect } from '@playwright/test';

// Pages ask GitHub for the latest release. Answer here so tests never depend
// on the internet or on GitHub's rate limit for shared CI addresses.
export const latestReleaseTag = 'v9.9.9';

export const test = base.extend({
  githubReleases: [async ({ page }, use) => {
    const requests = [];
    await page.route('https://api.github.com/**', (route) => {
      requests.push(route.request().url());
      return route.fulfill({ json: { tag_name: latestReleaseTag, html_url: 'https://github.com/Mahcks/blockbusterr/releases/tag/v9.9.9' } });
    });
    await use(requests);
  }, { auto: true }],
});

export { expect };
