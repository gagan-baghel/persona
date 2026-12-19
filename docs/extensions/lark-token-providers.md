# Lark token providers

An extension can supply the access tokens of the user's Feishu / Lark apps, so the hub does not need the app's
**App Secret** at all. An app whose token source is such an extension has every call that would use its secret asked of
the extension instead: the tenant access token, the user tokens of the daily sync and meetings (from an authorization
code and from a refresh token), and the address of the bot's event long connection. How the extension gets them is its
own business: it may hold the secret somewhere else, use a credential of its own that the platform accepts for the app,
or ask another service. Persona's code holds no such logic and names no vendor's identity system.

This page describes the extension point, the manager's calls, the bounds and what is never recorded. The bot's side
(choosing the token source in Settings, the test, switching back) is in [bots.md](bots.md).

## The contribution

```json
"contributes": {"lark_token_providers": [{"id": "tokens", "name": "Example Tokens", "kinds": ["feishu"]}]}
```

- `id`: the contribution's id (`a-z0-9_-`). A setting names the provider as `<extension id>/<contribution id>`.
- `name` (1–80 characters, not only spaces, no control characters) is what the bot's settings list.
- `kinds`: the clouds it supplies tokens for, 1 or 2 of `feishu` (Feishu, and an app on a private deployment) and
  `lark` (Lark), each once. An app is offered only the providers that declare its cloud, and a call for another cloud is
  refused (`wrong_kind`).
- Several extensions may declare the same cloud; the user picks one per app. There is no exclusive claim.
- The program must speak the protocol. The manager asks a contribution only while its extension is enabled, without a
  problem, and with the contribution switched on (`Registry.LarkTokenProviderFor`).
- **Install consent.** The install page says plainly what it agrees to: "Supply Feishu / Lark app tokens: for the Feishu
  apps you set to get their tokens from it, Persona asks it for access tokens instead of using the app secret, and gives
  it the authorization codes and refresh tokens of the accounts you connect. It can act as those apps and as those
  accounts." The declared kinds are part of the permission digest (absent for every other extension, whose digests do
  not change), so an upgrade that adds a kind is agreed to again and lists the new kind under what grew; one that drops a
  kind or renames the contribution asks nothing.

## Methods

Namespace `lark_tokens.`, types in `schema/extension/protocol.schema.json` (`x-methods`). Only the manager calls them;
no other extension, device or token can. `domain` in every call is the open platform's base URL the hub uses with the
answer: `https://open.feishu.cn`, `https://open.larksuite.com`, or a private deployment's URL.

| Method | Parameters → answer | Notes |
| --- | --- | --- |
| `lark_tokens.tenant` | `{contribution, app_id, domain}` → `{access_token, expires_in}` | The app's tenant access token and its lifetime in seconds (at least 1). The hub keeps it and asks again 5 minutes before it runs out, when the platform refused it, or for a test: **every call must answer a newly obtained token**, never one the provider kept, since the hub asks only when the one it holds will not do. |
| `lark_tokens.user` | `{contribution, app_id, domain, grant_type, code?, redirect_uri?, code_verifier?, refresh_token?}` → `{access_token, expires_in, refresh_token?, refresh_token_expires_in?, scope?, token_type?}` | `grant_type` is `authorization_code` (with the `code` the authorization page redirected with, the `redirect_uri` it was opened with and the PKCE `code_verifier` when there is one) or `refresh_token` (with the `refresh_token`). The answer is what the platform's token endpoint answers: a `refresh_token` absent keeps the old one, `refresh_token_expires_in` absent or 0 is unknown, `scope` is space-separated. The platform rotates refresh tokens, so the hub calls this once per code or refresh token and never retries it; the provider must not either, after the platform answered. |
| `lark_tokens.endpoint` | `{contribution, app_id, domain}` → `{url, client_config?}` | The event long connection's address (`wss://…`) and the client settings that came with it, `{reconnect_count?, reconnect_interval?, reconnect_nonce?, ping_interval?}` in seconds, as the platform's endpoint call answers them. Asked at start and on every reconnect. |

Errors a provider answers with a code (`RPCError.code`):

| Code | Meaning | What the hub does |
| --- | --- | --- |
| `invalid_grant` | `lark_tokens.user`: the code or refresh token is no longer valid | The binding needs authorizing again, as when the platform says so itself |
| `rate_limited` | Too many requests; `data.retry_after` in seconds | Waits, as for the platform's own rate limit |
| `refused` | The platform or the provider refused (the app is not set up for the provider's credential, for example) | Fails the call; the provider's words are shown |
| `unavailable` | It cannot supply tokens right now (its own credential is not ready, its service is down) | Fails the call; tried again at the next use |

Anything else is a failure with its words. The bot's calls stop at once on a failure asking again cannot change (`no_provider`,
`wrong_kind`, `refused`, `invalid_grant`, `too_long`, `bad_answer`, and the hub's own `rate_limited`); a timeout, `unavailable` or
another failure is retried with backoff, as a failed exchange with the secret is. An older provider that does not know a method (`unknown_method`,
`no_contribution`) is a failure that says so. A provider's `message` is for people: it never holds a token, a code, a
refresh token or a credential of its own.

## The manager's side

Code: `server/internal/extmgr/token_providers.go` (`Manager.larkTenantToken`, `Manager.larkUserToken`,
`Manager.larkEndpoint`, `Manager.larkTokenProviders`), `server/internal/extension/lark_token_providers.go`
(`Registry.LarkTokenProviders`, `Registry.LarkTokenProviderFor`).

- **No fallback.** An app whose token source is an extension never has its secret read or sent, by the hub or by the
  manager, whatever `hub.json` or the settings still hold. A provider that is missing, off, slow or refusing fails the
  call; nothing is retried another way. A setting that names no provider (only `manager.json` can) fails as
  `no_provider` with words that say to fix `manager.json`. Because nothing falls back, the provider extension's detail
  carries `turn_off_warnings` while the bot's app uses it, and the turn-off and uninstall confirmations show them.
- **Bounds**: 15 seconds per call (`larkTokenCallTimeout`); at most 120 calls per extension a minute (all its contributions together), the rest refused as
  `rate_limited` before they reach it. An answer is held to the schema: an access token of 1 to 16384 characters
  without spaces or control characters, `expires_in` at least 1, a refresh token of at most 16384 characters, `scope`
  at most 8192 characters, an endpoint address of at most 4096 characters that is a `wss://` URL (`ws://` only for an app
  whose own platform address is plain `http://`, as in tests). Anything else is refused (`too_long`, `bad_answer`).
- **Errors** are `*larkTokenError` with a code for callers (`no_provider`, `provider_off`, `wrong_kind`, `rate_limited`,
  `invalid_grant`, `refused`, `unavailable`, `failed`, `too_long`, `bad_answer`) and words that read in the asker's
  language (`hub-extension_lark_tokens.*`). The provider's own words are put on one line and clipped to 200 characters,
  and every value the request carried (the code, the code verifier, the refresh token, the redirect URI) is taken out of
  them first.
- **Never a value** in a log line, an error, an audit detail or an event: no access token, refresh token, authorization
  code, code verifier or redirect URI. The log says which provider was asked which call for which app, and the result
  code.
- **The record of each call**: every call is a `plugin_audit` row on the provider, `lark_token_issued` or
  `lark_token_failed`, actor `settings`, detail `{app_id, call, result}` where `call` is `tenant`, `user_code`,
  `user_refresh` or `endpoint` and `result` is `ok` or the error code. It reads with
  `GET /api/v1/extensions/-/audit?plugin=<provider>`.

## Writing a provider

- Declare the contribution, speak the protocol (a handler for the `lark_tokens` namespace), and answer the three methods for the
  apps the user set to use it. Answer only what the platform answered; never make up a lifetime.
- Keep no token longer than the platform's lifetime, and keep authorization codes and refresh tokens only as long as the
  call needs them: the hub persists the user's token pair itself.
- For the long connection, the platform's endpoint call (`POST <domain>/callback/ws/endpoint`) returns `{code, msg,
  data: {URL, ClientConfig}}`; answer `url` and `client_config` from it. The hub treats the address as the official endpoint's only
  when its host is on the app's own cloud (`feishu.cn` or Lark's domain, or a name under it).
- Test with a fake: the manager's tests (`server/internal/extmgr/token_providers_test.go`) run a made-up provider
  with synthetic values and never reach a real token endpoint.
