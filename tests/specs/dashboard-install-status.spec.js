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
