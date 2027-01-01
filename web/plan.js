// @ts-check

/**
 * @typedef {'pro' | 'business' | 'business_founding'} BillingPlan
 * @typedef {{
 *   enabled: boolean,
 *   environment: string,
 *   client_token: string,
 *   portal_url: string,
 *   plan: BillingPlan | '',
 *   status: string,
 *   payment_processing: boolean,
 *   founding_available: boolean
 * }} BillingAccount
 */

const BILLING_PATH = '/api/billing';
const CHECKOUTS_PATH = '/api/billing/checkouts';
const PADDLE_SCRIPT_URL = 'https://cdn.paddle.com/paddle/v2/paddle.js';
const PADDLE_SANDBOX_ENVIRONMENT = 'sandbox';
const PADDLE_PAYMENT_LINK_PARAMETER = '_ptxn';
const PADDLE_CHECKOUT_COMPLETED_EVENT = 'checkout.completed';
const AUTH_STATE_CHANGE_EVENT = 'loopaware:auth-state-change';
const AUTH_STATE_ATTRIBUTE = 'data-loopaware-auth-state';
const AUTH_STATE_AUTHENTICATED = 'authenticated';
const AUTH_STATE_UNAUTHENTICATED = 'unauthenticated';
const STATUS_PAST_DUE = 'past_due';
const STATUS_PAUSED = 'paused';

/** @type {Readonly<Record<BillingPlan, string>>} */
const PLAN_LABELS = Object.freeze({
  pro: 'Pro',
  business: 'Business',
  business_founding: 'Business at the founding price'
});

/** @type {Readonly<Record<string, string>>} */
const SUBSCRIPTION_STATUS_MESSAGES = Object.freeze({
  [STATUS_PAST_DUE]: 'Your last payment failed. Update your card to keep the plan.',
  [STATUS_PAUSED]: 'Your plan is paused.'
});

const MESSAGES = Object.freeze({
  loading: 'Loading your plan...',
  signedOut: 'Sign in with Google to choose a plan.',
  disabled: 'Online payment is not open yet. Email sales@mprlab.com to buy a plan.',
  choose: 'You are on the Free plan. Choose a plan below.',
  processing: 'Payment received. Your plan starts when Paddle finishes the payment.',
  opening: 'Opening the checkout...',
  accountFailed: 'We could not load your plan. Try again.',
  checkoutFailed: 'We could not open the checkout. Nothing was charged. Try again.'
});

/** @type {Readonly<Record<string, string>>} */
const CHECKOUT_ERROR_MESSAGES = Object.freeze({
  already_subscribed: 'You already have a plan. Reload this page to see it.',
  payment_processing: MESSAGES.processing,
  founding_sold_out: 'The founding price is sold out. Reload this page to see the current price.'
});

/**
 * @template {HTMLElement} ElementType
 * @param {string} elementID
 * @param {new () => ElementType} elementType
 * @returns {ElementType}
 */
function requireElement(elementID, elementType) {
  const element = document.getElementById(elementID);
  if (!(element instanceof elementType)) {
    throw new Error(`plan_page.missing_element: ${elementID}`);
  }
  return element;
}

const statusElement = requireElement('plan-status', HTMLElement);
const signInElement = requireElement('plan-sign-in', HTMLElement);
const optionsElement = requireElement('plan-options', HTMLElement);
const currentElement = requireElement('plan-current', HTMLElement);
const portalLink = requireElement('plan-portal-link', HTMLAnchorElement);
const refreshButton = requireElement('plan-refresh', HTMLButtonElement);
const proButton = requireElement('plan-buy-pro', HTMLButtonElement);
const businessButton = requireElement('plan-buy-business', HTMLButtonElement);
const foundingPriceElement = requireElement('plan-founding-price', HTMLElement);
const headerElement = requireElement('plan-header', HTMLElement);

/** @type {Promise<any> | null} */
let paddlePromise = null;

/** @returns {string} */
function apiOrigin() {
  return /** @type {any} */ (window).__LOOPAWARE_API_ORIGIN__;
}

/**
 * Renews an expired session and repeats the request.
 * @param {string} path
 * @param {RequestInit} options
 * @returns {Promise<Response>}
 */
function requestBilling(path, options) {
  return /** @type {any} */ (window).MPRUI.authenticatedFetch(headerElement, `${apiOrigin()}${path}`, options, {
    mutationReplay: 'authorization-before-domain-work'
  });
}

/**
 * Keeps the sign-in view when a request failed because the session ended.
 * @param {string} message
 * @param {{ options?: boolean, refresh?: boolean }} visible
 */
function renderFailure(message, visible) {
  if (headerElement.getAttribute(AUTH_STATE_ATTRIBUTE) !== AUTH_STATE_UNAUTHENTICATED) {
    render(message, visible);
  }
}

/**
 * @param {string} message
 * @param {{ signIn?: boolean, options?: boolean, current?: boolean, refresh?: boolean }} [visible]
 */
function render(message, visible = {}) {
  statusElement.textContent = message;
  signInElement.hidden = visible.signIn !== true;
  optionsElement.hidden = visible.options !== true;
  currentElement.hidden = visible.current !== true;
  refreshButton.hidden = visible.refresh !== true;
}

/** @param {BillingAccount} account */
function renderAccount(account) {
  if (!account.enabled) {
    render(MESSAGES.disabled);
    return;
  }
  if (account.plan) {
    portalLink.href = account.portal_url;
    const planMessage = `Your plan is ${PLAN_LABELS[account.plan]}.`;
    const statusMessage = SUBSCRIPTION_STATUS_MESSAGES[account.status];
    render(statusMessage ? `${planMessage} ${statusMessage}` : planMessage, { current: true });
    return;
  }
  if (account.payment_processing) {
    render(MESSAGES.processing, { refresh: true });
    return;
  }
  foundingPriceElement.hidden = !account.founding_available;
  proButton.onclick = () => openCheckout(account, 'pro');
  businessButton.onclick = () => openCheckout(account, account.founding_available ? 'business_founding' : 'business');
  render(MESSAGES.choose, { options: true });
}

async function loadAccount() {
  render(MESSAGES.loading);
  /** @type {BillingAccount} */
  let account;
  try {
    const response = await requestBilling(BILLING_PATH, { cache: 'no-store' });
    if (!response.ok) {
      throw new Error(`plan_page.account_request_failed: ${response.status}`);
    }
    account = await response.json();
    renderAccount(account);
  } catch (error) {
    renderFailure(MESSAGES.accountFailed, { refresh: true });
    throw error;
  }
  if (account.enabled && new URLSearchParams(window.location.search).has(PADDLE_PAYMENT_LINK_PARAMETER)) {
    await openPaymentLink(account);
  }
}

/**
 * Paddle.js opens the transaction that a payment link names when it starts.
 * @param {BillingAccount} account
 */
async function openPaymentLink(account) {
  try {
    await loadPaddle(account);
  } catch (error) {
    renderFailure(MESSAGES.checkoutFailed, { refresh: true });
    throw error;
  }
}

/**
 * @param {BillingAccount} account
 * @returns {Promise<any>}
 */
function loadPaddle(account) {
  paddlePromise ??= new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = PADDLE_SCRIPT_URL;
    script.onload = () => {
      const paddle = /** @type {any} */ (window).Paddle;
      if (account.environment === PADDLE_SANDBOX_ENVIRONMENT) {
        paddle.Environment.set(PADDLE_SANDBOX_ENVIRONMENT);
      }
      paddle.Initialize({ token: account.client_token, eventCallback: handlePaddleEvent });
      resolve(paddle);
    };
    script.onerror = () => {
      paddlePromise = null;
      script.remove();
      reject(new Error('plan_page.paddle_script_failed'));
    };
    document.head.append(script);
  });
  return paddlePromise;
}

/** @param {{ name?: string }} event */
function handlePaddleEvent(event) {
  if (event.name === PADDLE_CHECKOUT_COMPLETED_EVENT) {
    loadAccount();
  }
}

/** @param {boolean} disabled */
function setBuyButtonsDisabled(disabled) {
  proButton.disabled = disabled;
  businessButton.disabled = disabled;
}

/**
 * @param {BillingAccount} account
 * @param {BillingPlan} plan
 */
async function openCheckout(account, plan) {
  setBuyButtonsDisabled(true);
  render(MESSAGES.opening, { options: true });
  try {
    const response = await requestBilling(CHECKOUTS_PATH, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ plan })
    });
    const payload = await response.json();
    if (!response.ok) {
      renderFailure(CHECKOUT_ERROR_MESSAGES[payload.error] ?? MESSAGES.checkoutFailed, { options: true });
      return;
    }
    const paddle = await loadPaddle(account);
    paddle.Checkout.open({ transactionId: payload.transaction_id });
    render(MESSAGES.choose, { options: true });
  } catch (error) {
    renderFailure(MESSAGES.checkoutFailed, { options: true });
    throw error;
  } finally {
    setBuyButtonsDisabled(false);
  }
}

/** @param {string | null} authState */
function renderAuthState(authState) {
  if (authState === AUTH_STATE_AUTHENTICATED) {
    loadAccount();
  } else if (authState === AUTH_STATE_UNAUTHENTICATED) {
    render(MESSAGES.signedOut, { signIn: true });
  }
}

refreshButton.addEventListener('click', loadAccount);
headerElement.addEventListener(AUTH_STATE_CHANGE_EVENT, (event) => {
  renderAuthState(/** @type {CustomEvent<{ status: string }>} */ (event).detail.status);
});
renderAuthState(headerElement.getAttribute(AUTH_STATE_ATTRIBUTE));
