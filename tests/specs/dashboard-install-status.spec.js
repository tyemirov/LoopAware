// @ts-check
import { test, expect } from '@playwright/test';
import { resolveTestConfig } from '../helpers/config.js';
import { buildSessionCookie } from '../helpers/auth.js';
import { buildAdminUser, buildUniqueName, buildUniqueOrigin, createTestSite, openDashboard, selectSite } from '../helpers/fixtures.js';
import { apiRequest, collectVisit, listSites } from '../helpers/api.js';

const config = resolveTestConfig();
const adminUser = buildAdminUser(config);
const adminCookie = buildSessionCookie(config, adminUser);

test('install status confirms an accepted visit and allows a blocked address', async ({ page }) => {
  const site = await createTestSite(config, adminCookie, {
    name: buildUniqueName('Install Status'),
    allowedOrigin: buildUniqueOrigin('install'),
    ownerEmail: config.adminEmail
  });
  const blockedOrigin = buildUniqueOrigin('install-blocked');
  const requestWidgetConfig = async () => {
    const { response } = await apiRequest({
      baseURL: config.baseURL,
      path: `/public/widget-config?site_id=${site.id}`,
      origin: blockedOrigin
    });
    return response.status;
  };

  await openDashboard(page, config, adminUser);
  await selectSite(page, site.id);
  const traffic = page.locator('[data-install-collector="traffic"]');
  await expect(traffic).toContainText('Waiting for the first event');
  await expect(page.locator('#install-status-blocked')).toBeHidden();

  await collectVisit(config, site, { url: `${site.allowed_origin}/post` });
  expect(await requestWidgetConfig()).toBe(403);
  await page.locator('#install-status-refresh').click();
  await expect(traffic).toContainText(`from ${site.allowed_origin}`);
  const blockedRow = page.locator(`[data-blocked-origin="${blockedOrigin}"]`);
  await expect(blockedRow).toContainText('Feedback widget');

  await blockedRow.getByRole('button', { name: `Allow ${blockedOrigin}` }).click();
  await expect(page.locator('#site-status')).toContainText('Site updated');
  await expect(page.locator('#install-status-blocked')).toBeHidden();
  const payload = await listSites(config, adminCookie);
  expect(payload.sites.find((entry) => entry.id === site.id).allowed_origin).toBe(`${site.allowed_origin} ${blockedOrigin}`);
  expect(await requestWidgetConfig()).toBe(200);
});

test('two blocked addresses can be allowed during one save', async ({ page }) => {
  const site = await createTestSite(config, adminCookie, {
    name: buildUniqueName('Install Status Pair'),
    allowedOrigin: buildUniqueOrigin('install-pair'),
    ownerEmail: config.adminEmail
  });
  const blockedOrigins = [buildUniqueOrigin('install-pair-first'), buildUniqueOrigin('install-pair-second')];
  // The server records a second new address of one client on a request after the backoff wait.
  await expect
    .poll(async () => {
      for (const origin of blockedOrigins) {
        const { response } = await apiRequest({ baseURL: config.baseURL, path: `/public/widget-config?site_id=${site.id}`, origin });
        expect(response.status).toBe(403);
      }
      const { payload: status } = await apiRequest({ baseURL: config.baseURL, path: `/api/sites/${site.id}/install-status`, cookie: adminCookie });
      return status.blocked_origins.length;
    })
    .toBe(blockedOrigins.length);
  await openDashboard(page, config, adminUser);
  await selectSite(page, site.id);
  /** @type {() => void} */
  let releaseFirstSave = () => {};
  const firstSaveReleased = new Promise((resolve) => { releaseFirstSave = () => resolve(undefined); });
  await page.route(`**/api/sites/${site.id}`, async (route) => {
    await firstSaveReleased;
    await route.continue();
  });
  for (const origin of blockedOrigins) {
    await page.getByRole('button', { name: `Allow ${origin}` }).click();
  }
  releaseFirstSave();
  await expect(page.locator('#install-status-blocked')).toBeHidden();
  const payload = await listSites(config, adminCookie);
  expect(payload.sites.find((entry) => entry.id === site.id).allowed_origin).toBe([site.allowed_origin, ...blockedOrigins].join(' '));
});

test('a refused blocked address does not stay in the form', async ({ page }) => {
  const [site, otherSite] = [
    await createTestSite(config, adminCookie, { name: buildUniqueName('Refused Address'), allowedOrigin: buildUniqueOrigin('refused'), ownerEmail: config.adminEmail }),
    await createTestSite(config, adminCookie, { name: buildUniqueName('Address Owner'), allowedOrigin: buildUniqueOrigin('address-owner'), ownerEmail: config.adminEmail })
  ];
  const { response } = await apiRequest({ baseURL: config.baseURL, path: `/public/widget-config?site_id=${site.id}`, origin: otherSite.allowed_origin });
  expect(response.status).toBe(403);
  await openDashboard(page, config, adminUser);
  await selectSite(page, site.id);
  await page.getByRole('button', { name: `Allow ${otherSite.allowed_origin}` }).click();
  await expect(page.locator('#site-status')).toContainText('A site for this allowed origin already exists.');
  await expect(page.locator('#edit-site-origin')).toHaveValue(site.allowed_origin);

  const renamed = buildUniqueName('Renamed Address');
  await page.locator('#edit-site-name').fill(renamed);
  await expect(page.locator('#site-status')).toContainText('Site updated');
  const payload = await listSites(config, adminCookie);
  expect(payload.sites.find((entry) => entry.id === site.id)).toMatchObject({ name: renamed, allowed_origin: site.allowed_origin });
});

for (const refusedPosition of ['first', 'second']) {
  test(`a blocked address refused ${refusedPosition} does not affect the other edits`, async ({ page }) => {
    const site = await createTestSite(config, adminCookie, { name: buildUniqueName('Queued Address'), allowedOrigin: buildUniqueOrigin('queued'), ownerEmail: config.adminEmail });
    const otherSite = await createTestSite(config, adminCookie, { name: buildUniqueName('Queued Owner'), allowedOrigin: buildUniqueOrigin('queued-owner'), ownerEmail: config.adminEmail });
    const acceptedOrigin = buildUniqueOrigin('queued-accepted');
    const clickedOrigins = refusedPosition === 'first' ? [otherSite.allowed_origin, acceptedOrigin] : [acceptedOrigin, otherSite.allowed_origin];
    await expect
      .poll(async () => {
        for (const origin of clickedOrigins) {
          const { response } = await apiRequest({ baseURL: config.baseURL, path: `/public/widget-config?site_id=${site.id}`, origin });
          expect(response.status).toBe(403);
        }
        const { payload: status } = await apiRequest({ baseURL: config.baseURL, path: `/api/sites/${site.id}/install-status`, cookie: adminCookie });
        return status.blocked_origins.length;
      })
      .toBe(clickedOrigins.length);
    await openDashboard(page, config, adminUser);
    await selectSite(page, site.id);
    /** @type {() => void} */
    let releaseFirstSave = () => {};
    const firstSaveReleased = new Promise((resolve) => { releaseFirstSave = () => resolve(undefined); });
    await page.route(`**/api/sites/${site.id}`, async (route) => {
      await firstSaveReleased;
      await route.continue();
    });
    for (const origin of clickedOrigins) {
      await page.getByRole('button', { name: `Allow ${origin}` }).click();
    }
    const renamed = buildUniqueName('Renamed Queue');
    await page.locator('#edit-site-name').fill(renamed);
    releaseFirstSave();
    await expect
      .poll(async () => {
        const payload = await listSites(config, adminCookie);
        const stored = payload.sites.find((entry) => entry.id === site.id);
        return [stored.name, stored.allowed_origin];
      })
      .toEqual([renamed, `${site.allowed_origin} ${acceptedOrigin}`]);
    await expect(page.locator('#edit-site-origin')).toHaveValue(`${site.allowed_origin} ${acceptedOrigin}`);
  });
}
