# Billing

[Project overview](../README.md)

LoopAware sells the Pro and Business plans of the hosted service through Paddle.
Online payment is off until the server configuration contains a `billing` section.

## How it works

1. A signed-in customer opens `/plan/` and chooses a plan.
2. The server creates a Paddle transaction and records which account opened it, and in which Paddle environment.
3. The page opens the Paddle checkout. Paddle collects the email address, the card, and the tax details.
4. The server reads the subscription from Paddle each time the page asks for the plan.

Paddle owns the payment state, so LoopAware needs no webhook.
A Paddle payment link opens the same page with the transaction in `_ptxn`. The customer signs in, and the page opens that checkout.
LoopAware sends Paddle the plan and its own checkout ID. It does not send the account's email address.

## Set up Paddle

Complete these steps in a Paddle sandbox account first, and then in the live account.

1. Create one recurring monthly price for each plan: $39 for Pro, $99 for Business, and $49 for Business at the founding price.
2. Set the default payment link to `https://loopaware.mprlab.com/plan/`. Paddle creates no transaction without one.
3. In the live account, request website approval for `loopaware.mprlab.com`. The sandbox needs no approval.
4. Create an API key that can write transactions, and read transactions, subscriptions, and adjustments.
5. Create a client-side token.
6. Copy the customer portal link.

## Configure the server

Add this section to the runtime YAML file. Every field is required when the section is present, and the server stops at startup if one is missing.
The environment must be exactly `sandbox` or `production`. Sandbox checkouts do not count after the change to `production`.

```yaml
billing:
  environment: "sandbox" # or "production"
  api_key: "${PADDLE_API_KEY}"
  client_token: "${PADDLE_CLIENT_TOKEN}"
  customer_portal_url: "https://sandbox-customer-portal.paddle.com/cpl_..."
  price_ids:
    pro: "pri_..."
    business: "pri_..."
    business_founding: "pri_..."
```

The API key is secret. The browser receives the client token and the portal link.

## Limits

- The founding price stops after 10 accounts have paid it. Before each founding checkout, the server reads the unresolved founding checkouts from Paddle. A cancellation does not put a place back on sale. An account that opened a founding checkout before the tenth payment can still pay, so compare the count with Paddle when the last places sell.
- The founding price does not change to $99 by itself. Change the subscription's price in Paddle after 12 months.
- LoopAware does not limit any feature by plan, and it does not enforce the 30-day trial.
- A customer changes plans by email. Annual and self-hosted licenses are also sold by email.
