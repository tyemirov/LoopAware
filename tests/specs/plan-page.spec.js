// @ts-check
import { test, expect } from '@playwright/test';
import { resolveTestConfig } from '../helpers/config.js';
import { buildAdminUser, openAuthenticatedPage } from '../helpers/fixtures.js';

const config = resolveTestConfig();
const adminUser = buildAdminUser(config);
const PLAN_PATH = '/plan/';
const ACCOUNT_URL_PATTERN = /\/api\/billing$/;
const CHECKOUTS_URL_PATTERN = /\/api\/billing\/checkouts$/;
const PADDLE_SCRIPT_URL = 'https://cdn.paddle.com/paddle/v2/paddle.js';
const PADDLE_SANDBOX_STYLE_URL = 'https://sandbox-cdn.paddle.com/paddle/v2/assets/css/paddle.css';
const TRANSACTION_ID = 'txn_plan_page';
const PADDLE_STUB = `(() => {
  const calls = { environments: [], tokens: [], paymentLinks: [], checkouts: [], styleState: 'pending' };
  window.__paddleCalls = calls;
  window.Paddle = {
    Environment: { set: (environment) => calls.environments.push(environment) },
    Initialize: ({ token }) => {
      calls.tokens.push(token);
      calls.paymentLinks.push(new URLSearchParams(window.location.search).get('_ptxn'));
      const style = document.createElement('link');
      style.rel = 'stylesheet';
      style.href = '${PADDLE_SANDBOX_STYLE_URL}';
      style.onload = () => { calls.styleState = 'loaded'; };
      style.onerror = () => { calls.styleState = 'blocked'; };
      document.head.append(style);
    },
    Checkout: { open: ({ transactionId }) => calls.checkouts.push(transactionId) }
  };
})();`;
const FREE_ACCOUNT = Object.freeze({
  enabled: true,
  environment: 'sandbox',
  client_token: 'test_plan_page',
  portal_url: 'https://sandbox-customer-portal.paddle.com/plan-page',
  plan: '',
  status: '',
  payment_processing: false,
  founding_available: false
});

/**
 * Serves each response in order and repeats the last one.
 * @param {import('@playwright/test').Page} page
 * @param {RegExp} url
 * @param {{ status: number, body: object }[]} responses
 * @returns {Promise<{ count: number }>}
 */
async function stubBillingResponses(page, url, responses) {
  const requests = { count: 0 };
  await page.route(url, async (route) => {
    const response = responses[Math.min(requests.count, responses.length - 1)];
    requests.count += 1;
    await route.fulfill({ status: response.status, contentType: 'application/json', body: JSON.stringify(response.body) });
  });
  return requests;
}

test.beforeEach(async ({ page }) => {
  await page.route(PADDLE_SCRIPT_URL, (route) => route.fulfill({ contentType: 'application/javascript', body: PADDLE_STUB }));
  await page.route(PADDLE_SANDBOX_STYLE_URL, (route) => route.fulfill({ contentType: 'text/css', body: '' }));
});

test('plan page opens the checkout that a Paddle payment link names', async ({ page }) => {
  await stubBillingResponses(page, ACCOUNT_URL_PATTERN, [{ status: 200, body: FREE_ACCOUNT }]);
  await openAuthenticatedPage(page, config, adminUser, `${PLAN_PATH}?_ptxn=${TRANSACTION_ID}`);

  await expect.poll(() => page.evaluate(() => /** @type {any} */ (window).__paddleCalls)).toEqual({
    environments: ['sandbox'],
    tokens: [FREE_ACCOUNT.client_token],
    paymentLinks: [TRANSACTION_ID],
    checkouts: [],
    styleState: 'loaded'
  });
});

test('plan page loads Paddle only for a payment', async ({ page }) => {
  await stubBillingResponses(page, ACCOUNT_URL_PATTERN, [{ status: 200, body: FREE_ACCOUNT }]);
  await openAuthenticatedPage(page, config, adminUser, PLAN_PATH);

  await expect(page.locator('#plan-options')).toBeVisible();
  expect(await page.evaluate(() => '__paddleCalls' in window)).toBe(false);
});

test('plan page renews an expired session before it loads the plan and opens the checkout', async ({ page }) => {
  const expiredSession = { status: 401, body: { error: 'unauthorized' } };
  const accountRequests = await stubBillingResponses(page, ACCOUNT_URL_PATTERN, [expiredSession, { status: 200, body: FREE_ACCOUNT }]);
  const checkoutRequests = await stubBillingResponses(page, CHECKOUTS_URL_PATTERN, [
    expiredSession,
    { status: 201, body: { transaction_id: TRANSACTION_ID } }
  ]);
  await openAuthenticatedPage(page, config, adminUser, PLAN_PATH);

  await expect(page.locator('#plan-options')).toBeVisible();
  expect(accountRequests.count).toBeGreaterThan(1);
  await page.locator('#plan-buy-pro').click();

  await expect.poll(() => page.evaluate(() => /** @type {any} */ (window).__paddleCalls?.checkouts)).toEqual([TRANSACTION_ID]);
  expect(checkoutRequests.count).toBe(2);
});
