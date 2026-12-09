# Artifact Share

A small self-hosted place where your team's AI agents publish HTML pages and people read, comment on and share them.

Claude builds a self-contained HTML page — a report, a plan, a dashboard, an explainer — and
publishes it through an MCP connector. Everyone in your Google Workspace domain can open it, edit it from their own
Claude, and leave comments on the text. Comments go back to the agents: "fix what the reviewers flagged" is one prompt.
People outside the team get access by a one-time link or a verified email address.

One Go binary and Postgres. No Node, no CDN, no telemetry.

## Features

- **MCP connector with OAuth.** Works as a custom connector in claude.ai / Claude Desktop and as an HTTP MCP server
  in Claude Code. Dynamic client registration, PKCE, rotating refresh tokens. Registration accepts Claude's hosted
  callbacks and loopback redirects only, so other MCP clients need a change in `internal/oauth/register.go`.
- **Immutable versions.** Every publish is a new version with author and note. Agents publish full content or exact
  edits against a base version; a stale base gets `version-conflict` instead of overwriting a colleague's change.
- **Wiki model.** Every member sees and edits every artifact they have a link to. There is no global index: an
  artifact is reached by its URL, and the home page lists what you created, edited or opened recently.
- **Annotations.** Select text, press `+`, comment. Comments are anchored to text, not DOM, so they survive edits.
  Agents list, add, reply to and resolve them over MCP.
- **Guests.** One-time links, email verification with a 6-digit code and member approval, or email invites with a
  single-use code. A guest sees only the current version of that one artifact. Email guests can comment; their text
  reaches agents wrapped as untrusted input, and agents cannot reply to or close their threads.
- **Large documents.** Up to 20 MB per version. Agents read in slices, or download a short-lived capability URL with
  a shell.
- **Retention.** Artifacts nobody edited or opened for 183 days are soft-deleted, then purged 14 days later.
  `RETENTION=off` keeps them forever.

## Security model

- Artifact HTML is served from `/raw` into a sandboxed iframe with an opaque origin (`sandbox` without
  `allow-same-origin`) and a CSP with `connect-src 'none'`, no third-party scripts or styles, and only `data:` /
  `blob:` images and media. An artifact's scripts run, but they cannot read the service's session, call its API,
  fetch anything or load remote resources. Navigating away and opening popups stay possible. `/raw` answers
  only frame loads, so an artifact never renders as a bare page at the service's URL.
- Host the service on its own registrable domain. A script that escaped the sandbox onto this origin would be
  same-site with everything under the same parent domain.
- Session and guest cookies are `__Host-`, `Secure`, `HttpOnly`, signed and typed. Every state-changing browser
  request checks `Origin`. MCP uses bearer tokens only; browser endpoints use cookies only.
- Members are Google accounts of `MEMBER_DOMAIN`, the Workspace's primary domain (the ID token's `hd` claim);
  addresses on secondary domains of the same Workspace are not members. Offboarding is one SQL statement:
  `UPDATE users SET disabled_at = now() WHERE email = '…'` ends the session and every MCP token at once.
- Per-IP (IPv6 per /64) and per-principal rate limits on the API, MCP, OAuth and guest flows; request bodies are
  capped before authentication (1 MB on the browser API, 64 KB on OAuth), only MCP takes up to 48 MB.

## Quick start

Requirements: Go 1.27+, Docker (for Postgres).

```sh
make run
```

This starts Postgres from `docker-compose.yml` and the server on http://localhost:8080 with a dev login form
instead of Google (any `@example.com` address) and mail printed to the log. Then connect Claude Code:

```sh
claude mcp add --transport http artifact-share http://localhost:8080/mcp
```

Run `/mcp` in Claude Code, sign in through the browser, allow access, and ask Claude to publish a page.

Everything in Docker instead: `docker compose --profile app up --build`.

## Deploying

1. **Postgres.** An empty database; migrations run on boot.
2. **Google OAuth client.** In Google Cloud Console create an OAuth client of type *Web application* with the
   redirect URI `https://share.example.com/auth/google/callback`. An *Internal* consent screen keeps it to your
   Workspace. Personal Gmail accounts cannot sign in: membership is the Workspace domain.
3. **Mail.** Guest codes and invites need mail: SMTP or Amazon SES.
4. **TLS.** Run behind a reverse proxy that terminates HTTPS. Cookies are `Secure`, so plain HTTP works only on
   `localhost`. Set `TRUSTED_PROXIES` to the proxy's addresses so client IPs come from `X-Forwarded-For`; the proxy
   must append the client address to that header. Behind Cloudflare, list Cloudflare's ranges as well.
5. **Run** the image (`docker build -t artifact-share .`) or the binary (`make build`) with the variables below.

Then add the connector for your team:

- claude.ai / Claude Desktop: an organization Owner adds a custom connector once (*Organization settings →
  Connectors → Add → Custom → Web*) with the URL `https://share.example.com/mcp`. Each member then connects it and
  signs in.
- Claude Code: `claude mcp add --transport http artifact-share https://share.example.com/mcp`.

The service's `/connect` page shows the same instructions with your URL.

## Configuration

All configuration is environment variables.

| Variable | Default | |
|---|---|---|
| `BASE_URL` | — | Public URL, e.g. `https://share.example.com`. Required. |
| `DATABASE_URL` | — | Postgres URL, e.g. `postgres://user:pass@host:5432/artifact_share?sslmode=require`. Required. |
| `MEMBER_DOMAIN` | — | Primary domain of the Google Workspace whose accounts are members, e.g. `example.com`. Required. |
| `SESSION_KEY` | — | Random secret, at least 32 characters; signs cookies and derives HMAC keys. Required. |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | — | Google OAuth client. Required unless `DEV_LOGIN=true`. |
| `DEV_LOGIN` | `false` | Email + name form instead of Google. Refused with an `https` `BASE_URL`. |
| `ADDR` | `:8080` | Listen address. |
| `LOG_LEVEL`, `LOG_FORMAT` | `info`, `json` | `debug`/`info`/`warn`/`error`; `json` or `text`. |
| `SESSION_TTL` | `7d` | Browser session lifetime. |
| `MAIL_TRANSPORT` | — | `smtp`, `ses` or `log` (prints mail; refused with an `https` `BASE_URL`). Required. |
| `MAIL_FROM` | — | Sender, e.g. `Artifact Share <no-reply@example.com>`. Required for `smtp` and `ses`. |
| `SMTP_HOST`, `SMTP_PORT` | —, `587` | SMTP server. |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | — | SMTP PLAIN auth; omit for an unauthenticated relay. |
| `SMTP_TLS` | `starttls` | `starttls`, `tls` (implicit, usually port 465) or `none` (no credentials unless the host is `localhost`). |
| `SES_REGION` | — | AWS region for SES. Credentials come from the default AWS chain. |
| `SES_ROLE_ARN` | — | Optional role to assume for sending. |
| `TRUSTED_PROXIES` | loopback | Comma-separated CIDRs of your reverse proxies, whose `X-Forwarded-For` is trusted. |
| `RETENTION` | `183d` | Idle time before an artifact is soft-deleted; `off` disables it. |
| `PURGE_AFTER` | `14d` | Time before soft-deleted data is purged for good. |
| `MAINTENANCE_INTERVAL` | `24h` | How often retention and cleanup run. |
| `RATE_PER_IP_RPS`, `RATE_PER_IP_BURST` | `10`, `30` | Browser API limit per IP. |
| `RATE_PER_PRINCIPAL_RPS`, `RATE_PER_PRINCIPAL_BURST` | `20`, `60` | Limit per member, guest or token. |
| `RATE_MCP_PER_IP_RPS`, `RATE_MCP_PER_IP_BURST` | `50`, `200` | MCP limit per IP; hosted clients share egress IPs. |
| `RATE_OAUTH_REGISTER_PER_MINUTE`, `RATE_OAUTH_REGISTER_BURST` | `30`, `10` | OAuth client registration per IP. |
| `RATE_GUEST_INVITE_PER_HOUR`, `RATE_GUEST_INVITE_BURST` | `30`, `30` | Invite-code attempts per IP. |

Durations accept Go syntax (`90m`, `24h`) or whole days (`14d`). Calls to Google and AWS honour `HTTPS_PROXY`.

## MCP tools

`publish_artifact`, `get_artifact`, `list_versions`, `list_annotations`, `add_annotation`, `reply_annotation`,
`resolve_annotation`. Every `id` accepts the bare artifact id or its URL. The server sends usage instructions to the
client on connect, so agents need no extra prompt.

[`skills/artifact-share/SKILL.md`](skills/artifact-share/SKILL.md) is an optional Claude skill with authoring advice:
page width, diagrams, theming, staying inside the CSP.

## Development

`make run` for a local server, `make lint` for golangci-lint, `make build` for the binary.
[`CLAUDE.md`](CLAUDE.md) describes how every part works — access rules, annotations, guests, limits — and is the
place to start before changing the code.

## License

MIT
