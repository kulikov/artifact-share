# Artifact Share (artifact-share)

How the service works, for contributors and coding agents; the README covers running and deploying it.

Members (Google accounts of one `MEMBER_DOMAIN`) publish and edit self-contained HTML "artifacts" from their own
Claude through the MCP connector (`/mcp`). Every publish is a new immutable version; every member sees and edits
everything (wiki model). Outsiders get in by a verified email or a one-time guest link.

## Layout

Go module `github.com/kulikov/artifact-share`. Postgres through `sqlx` named queries (`internal/sqldb`): struct
fields map to snake_case columns without tags, a typed parameter needs `CAST(:p AS type)`, an empty array
`pq.StringArray{}`. Goose migrations in `migrations/postgres` run on boot. Configuration is environment variables
only (`internal/config`).

- `internal/service` — the op registry: one op = one `register(...)`. Snake-case names are also the MCP
  tool names. `OpSpec.Access` says who may call (member by default, `guest`, `anonymous-or-guest`, `member-or-guest`);
  `HumanOnly` / `MCPHidden` keep UI ops off MCP. MCP sees exactly `get_artifact`, `publish_artifact`,
  `list_versions`, `list_annotations`, `add_annotation`, `resolve_annotation`, `reply_annotation`; their `id` takes the bare id or any
  URL whose first path segment is the id.
- `internal/api` — `POST /api/v1/ops/<name>` (`{result}` / `{error:{code,message,details?}}`) authenticates by
  cookie only (member session or guest browser; an `ash_` bearer there is anonymous) and every POST needs `Origin`
  == `BASE_URL`, a missing one included; `/mcp` (bearer `ash_…` only, 48 MB body; a per-IP limit before the token lookup,
  `RATE_MCP_PER_IP_*` 50/s burst 200 — generous because hosted Claude shares egress IPs — then the per-token
  limit), `/raw/{id}/{version}` (artifact HTML with a `sandbox` CSP, `no-store`; only into a frame: a `Sec-Fetch-Dest` other than `iframe` is a 404, so a hostile artifact never renders as a bare page at the service's URL, while a browser that sends no such header still loads). `/raw` appends
  `toneProbe`, an inline script that posts the tone of the page's top edge (`{artifactShareTone: dark|light}`) to
  the viewer, which paints the top bar to match (the iframe starts below the bar, `--artifact-bar-h`, so the bar never
  covers content), and for a member or an email guest (`GuestAnnotator`) also the embedded `annotator.js` (see Annotations), so the served bytes are the
  stored content plus those scripts. The sandbox keeps members' scripts out of
  the service's origin, its session and every parent-domain cookie; a script that got this origin could call any
  same-site API as the viewer, so the service belongs on its own registrable domain or next to APIs with a strict
  CORS list. Only `allow-same-origin` lifts the opaque origin, so it never goes into the sandbox,
  and `connect-src` stays `'none'`. `/raw` loads no third-party code: no CDN in `script-src` /
  `style-src` (Google Fonts CSS only), `img-src`/`media-src` `data: blob:` — an `https:` there lets a
  script beacon the artifact out, whatever `connect-src` says. Self-navigation and popups can still leak
  an artifact; that residue is accepted. `/dl/{id}/{version}?exp=&sig=`
  is the `downloadUrl` from `get_artifact`: a 15-minute capability URL (HMAC-SHA256 over `id|version|exp`, key =
  HMAC(session key, `artifact-share-download`)), no cookie or bearer, per-IP limited, no view recorded. It serves
  the stored bytes as a `text/plain` attachment with `nosniff`, so the HTML never renders on our origin;
  any failure, a deleted artifact or version included, is a bare 404.
- `internal/ui` — server-rendered `html/template` pages + `go:embed` assets (`assets/app.css`,
  `assets/s.js`), plain HTML forms with POST → 303; every UI POST (and `/auth/logout`) needs `Origin` ==
  `BASE_URL`. JS is `s.js` (the `/s` redeem click, the email-code gate, the copy button, the artifact bar's
  light/dark switch from the `/raw` tone message) and, on a member's or an email guest's artifact page, `annotations.js`; both load
  without `defer` before the iframe, so no message is missed. No Node, no pnpm.
  Artifact text reaches pages only through template auto-escaping; content only via the `/raw` iframe.
- `internal/auth` — Google login (or the local dev form), signed cookies `__Host-artifact_share_*` (Path=/) and the
  path-scoped `__Secure-artifact_share_flash`, always `Secure` — Chrome accepts that on `http://localhost`, so a
  renamed or un-prefixed cookie is a regression, not a local fix. Every signed payload carries `typ`
  (`session|state|return|consent|flash`) and decoders reject a foreign one; logout and a login without a safe
  `return` clear the return cookie. `__Host-artifact_share_member_hint=1` (unsigned, 1 year) is set by every login
  and cleared by logout; it only makes an artifact URL without access redirect to sign-in instead of showing
  the email gate, and grants nothing. Every member login and logout also rotates `__Host-artifact_share_browser`,
  so guest bindings never pass between a colleague and the next person on that browser.
- `internal/oauth` — MCP OAuth (DCR, PKCE, consent, tokens). `/oauth/register` accepts only the claude.ai /
  claude.com MCP callbacks and `http://localhost|127.0.0.1` (per-IP limit `RATE_OAUTH_REGISTER_*`, 30/min).
  The consent page never shows the DCR `client_name`: it names the client by its callback and its POST needs
  `Origin` == `BASE_URL`. A code is consumed only after client, redirect URI and PKCE check out.
- Refresh tokens rotate inside a grant family (`family_id`) whose absolute `grant_expires_at` is fixed at the
  code exchange (+14 days) and caps every successor and access token, so a connector re-runs the login every 14
  days. A rotation race or a reuse within 60 s of the rotation is `invalid_grant` and revokes nothing; an older
  reuse revokes only that family, never other grants of the same client and user. A rotation and a family
  revocation both take `pg_advisory_xact_lock(hashtext(family_id))` first, so a rotation can never mint a live
  successor into a family being revoked.

## Access

- Member = non-empty `@MEMBER_DOMAIN` email with a `users` row whose `disabled_at` is NULL; checked on every
  session request and every MCP token. **Offboarding = `UPDATE users SET disabled_at = now() WHERE email = …`**
  — the session, MCP tokens and refresh (14 days) die at once.
- Guest = the `__Host-artifact_share_browser` cookie (set by `GET /s` and by an artifact URL) whose sha256 is
  bound either to a redeemed, unrevoked link younger than 30 days, or to an approved, unrevoked email guest
  (`share_guest_browsers.verified_at` within 30 days). Three kinds: anonymous one-time link, an email that
  asked and a colleague allowed, an email a colleague invited. `requireGrant` (page, `/raw`, `guest_view`, page
  views) and `HasAnyGrant` (the guest-vs-anonymous 404) check both. A guest sees only the current version of
  that artifact (`/{id}/{slug}`; `/raw/{id}/{any}` always serves the current version, so a frame survives a new
  publish); everything else is 404. A binding lives with the browser, not the person: on a shared device
  everyone using that browser profile has the guest's access for up to 30 days, unless a colleague logs in or
  out there (which rotates the cookie).
- One annotation identity per browser per artifact, and nothing is ever unbound to get it: the browser's most
  recent `share_guest_browsers` row on the artifact (any state, within 30 days, `LatestBinding`) decides who
  annotates, and only when that guest is approved, not denied, not revoked; a pending one shows "waiting for
  approval" instead of the confirm link. Access stays `FindGrant`, so a pending or denied person on a shared
  browser can neither write as the approved guest nor take their access away. The resolver is `GuestAnnotator`
  (email bindings only, a link grant never annotates, nothing from the client), used by the page render, the
  `/raw` annotator injection and every annotation op.
- Google login checks the ID token's `hd` claim against `MEMBER_DOMAIN`; the OAuth client must list
  `BASE_URL/auth/google/callback` as a redirect URI.

## URLs

Canonical artifact URL `/{id}/{slug}`; sub-pages `/{id}/{slug}/history`, `/{id}/{slug}/share`, an old version
`?version=N`, UI POSTs under the same prefix. `id` is routed by `model.ArtifactIDPattern` (`[a-z2-7]{12}`), so it
never shadows `/s`, `/connect`, `/auth`, … The slug is derived from the current title at render time
(`service.ArtifactPath`, Russian transliterated, ≤60 chars, `untitled` when empty) and never stored: lookup is
by id only, and a missing or stale slug gets a 301 to the current one with the query kept. Every emitted URL
(MCP `url`, redeem `url`, UI links, redirects) is canonical. The sign-in `return` allowlist
(`auth.isSafeReturnPath`) accepts `/{id}…` and `/oauth/authorize` only.

## No index, soft deletes, retention

Nothing lists everyone's artifacts — no op, no MCP tool, no page. An artifact is reached by its URL (12-char
random id) or from `/`, the signed-in colleague's own list: what they created, published a version of or opened
(page view or MCP `get_artifact`) in the last 14 days (`list_recent_artifacts`, browser-only, built from
`artifact_versions.created_by` and `artifact_views.user_id`). The connect instructions live on `/connect`.

- Deletion is browser-only (history page, `delete_artifact` / `delete_version`) and author-only: only the
  artifact's `created_by` (the v1 author) may delete, anyone else gets `not-artifact-author` (403) and sees no
  Delete controls. A version is deletable only if it is not current (`version-is-current`, 409) — publish a fixed
  version first. `reverted_from` may point at a deleted version.
- Deletion is soft: `deleted_at` / `deleted_by` on `artifacts`, `artifact_versions`, `artifact_annotations` and
  `artifact_annotation_replies`, and every store read
  filters on `deleted_at IS NULL` — pages, `/raw`, MCP, publish, guest grants and redeem (`link-not-found`) all
  treat it as gone. A new query on these tables that forgets the filter resurrects deleted content.
- `artifact_views` gets one row per member page view, guest page view (with `share_link_id` or
  `share_guest_id`) and MCP `get_artifact` (`viewer_kind` `member|guest|mcp`), never for `/raw`, history, share
  or a 301 hop; each view bumps `artifacts.last_viewed_at`. A failed insert only logs.
- `internal/maintenance` runs at boot and every `MAINTENANCE_INTERVAL` (24h) under `pg_try_advisory_lock`
  (a second pod skips): soft-deletes (system, `deleted_by` NULL) artifacts idle — no edit, no view — for
  `RETENTION` (183d; `off` skips this step), then hard-deletes artifacts deleted longer than `PURGE_AFTER`
  (14d) with their versions, links, views and annotations, plus deleted versions, annotations and replies older than
  that (a version's views stay), deletes `oauth_clients` registered over 24h ago that never got a code or a token,
  guest codes older than a day, and never-approved email guest rows 30 days after their denial, revocation or
  request. Revoked once-approved guests stay until their artifact is purged, so its views keep their guest.
  `share_guests` / `share_guest_codes` cascade from `artifacts`, `share_guest_browsers` from `share_guests`, so
  purging an artifact takes them along.

## Annotations

A member selects text on the artifact page, presses "+", writes a comment; agents list, add and resolve them over
MCP. Table `artifact_annotations` (`ON DELETE CASCADE` from `artifacts`, soft delete, author-only), anchored by
text, never by DOM: `quote` + 32 code points of `prefix` / `suffix` + `position` (a tie-break hint, in UTF-16 code
units like a JS string index) + the `version` it was made on. Every mutation bumps `artifacts.last_viewed_at`, so a
discussed artifact is never idle-deleted. `Create` locks the artifact row before checking the version, and
`delete_version` reads and moves the version's annotations under the same lock, so neither can interleave.

- No annotation data enters the sandbox. `annotator.js` (in the frame) indexes the frame's text, posts it to the
  parent (`{artifactShareText: {seq, text}}`), reports selections as offsets into it and paints offset ranges with the
  CSS Custom Highlight API — it never touches the artifact's DOM. `annotations.js` (the parent) anchors every
  annotation against that text (exact occurrences scored on context, Hypothesis-style), turns a selection into a
  quote, and owns "+", the composer, the panel and every API call; it builds DOM only with `textContent`, because
  bodies and quotes are colleague-written.
- The text model exists twice and the two must change together: `annotation_text.go` (static HTML, for agents)
  and the indexer in `annotator.js` (live DOM). Both take text nodes under `<body>`, skip `script style noscript
  template textarea`, put a space around the same block tags and `<br>`, collapse `[ \t\n\r\f\v\u00a0]` runs
  to one space and trim. A drift makes agent annotations land on the wrong occurrence or nowhere.
- `add_annotation` from a browser stores the client's anchor as is (the reader may have selected script-built
  text); from MCP the quote is normalized as an HTML fragment and matched in the version's static text
  (literal first, then as an HTML fragment; `quote-ambiguous` / `quote-not-found` with candidates numbered over all
  occurrences, `occurrence` to pick one); only a quote with no static occurrence falls back to the text of
  `<script>` / `<template>` (script-built text), stored unverified. `_embedded.quoteInCurrentHtml` on MCP list items
  is true / false / null (null = not checkable from HTML); `get_artifact` carries `_embedded.openAnnotations` on
  its first slice.
- `delete_version` never deletes an annotation: it moves the version's annotations to the current version. A quote
  still in the current HTML is kept (context recomputed, or cleared when only the scripts have it); a quote that was
  in the deleted version's HTML and is gone is detached (quote and context cleared, body kept); a quote that never
  was in the HTML (runtime-computed text) keeps the quote but loses its context. A deleted version's text never
  survives in an annotation.
- Replies (`artifact_annotation_replies`, `ON DELETE CASCADE` from the annotation): `reply_annotation` from the
  browser and MCP, `delete_annotation_reply` browser-only, author-only and soft. Every annotation item carries
  `_embedded.replies`, oldest first; a colleague's reply never resolves or reopens its annotation, a guest's
  reply in a resolved thread reopens it in the same transaction.
- The page polls `list_annotations` every 5 s while the tab is visible and re-renders only when the result
  changed and nobody is typing (composer open, a panel textarea focused, a menu open); there is no push channel.
- Email guests annotate and reply too (`member-or-guest` on list / add / reply / delete / delete-reply; resolve and
  reopen stay member-only; MCP keeps exactly the member tools). The author is `created_by` or
  `created_by_guest_id` (CHECK exactly one; a guest delete sets `deleted_by_guest_id`). A thread belongs to the
  (artifact, email) of its root's `share_guests` row, so a re-invited guest sees their whole history: a guest
  lists only own threads with all their replies, replies only in own threads (a resolved one reopens), deletes only
  own entries there, and every foreign id is `not-found` — the predicate sits in the same SQL statement. Link-only
  guests get no panel, only "Want to comment? Confirm your email" (`?confirm=email` opens the email gate).
- A guest response is built by its own mapper (`GuestAnnotationItem`): colleagues appear as `{name}` only, no
  `via`, no colleague email; the guest's own entries keep their email. Colleagues and agents see
  `_embedded.guest {email}` on guest items and replies; the panel's Guest badge and "Visible to <email>" come only
  from it. Any colleague may soft-delete a guest entry; `openAnnotations` counts colleague threads only.
- Guest add keeps the browser anchor; `Create` compares its `version` with `current_version` under the artifact
  lock (`document-updated`, the composer offers Reload and keeps the draft across it in sessionStorage). Every
  guest page call, reads included, sends the page's guest id in `X-Artifact-Share-Guest`; a mismatch with the
  resolver, a missing header from a guest or a header from a member session is `guest-identity-changed` and the
  page reloads. 50 annotations + replies per guest email per artifact per 24 h, deleted ones included, counted
  under the artifact lock (`guest-annotation-limit`). MCP agents read guest threads, but `reply_annotation` and
  `resolve_annotation` into one are `guest-thread`: guest text is outside input, only humans answer and close it.
  Over MCP a guest's body, quote, prefix and suffix and each guest reply's body arrive wrapped in
  `<guest-text-<random>>…</…>` (a fresh random suffix per item, so the guest cannot close the tag): a guest's anchor is
  stored as the browser sent it, so it is guest text too. Stored values and the browser API stay raw.

## One-time links

Created only in the browser Share page (`create_share_link`); the URL `…/s#<token>` is shown once (flash
cookie) and must be redeemed within 7 days. `/s` sets the browser cookie; the "Open document" click posts
the fragment token to `redeem_share_link` (Origin must equal `BASE_URL`, the cookie is required and never
set there). The first browser wins; reopening in the same browser works; any other browser gets
`link-used`. A signed-in colleague on `/s` never redeems — they are sent to the artifact. Revoke cuts the
guest off on the next request.

## Guest access by email

An outsider proves mailbox control with a 6-digit code typed in the browser they read in; that browser is bound
to the (artifact, email) guest. Tables `share_guests` (state from timestamps: `pending|approved|denied|revoked|
expired`, one open row per artifact and email via a partial unique index), `share_guest_browsers`,
`share_guest_codes`.

- Entry: `/s` whose redeem answers `link-used|link-expired|link-revoked|link-not-found`, or an artifact URL
  opened by a browser without access and without the member hint. The gate reveals no title or content and
  never 301s to the slug (it is derived from the title).
- `request_guest_code` (`{token}` or `{artifactId}` + `email`) always returns a `codeId` for a valid address.
  A revoked link or a deleted / unknown artifact gets a random never-stored id and no mail; an id's existence is
  confirmable only by someone who already holds it, and their own mailbox reveals it anyway. Limits, counted
  from `share_guest_codes` under one service-wide advisory lock (per-key locks leave the IP and service-wide
  windows racy across artifacts and emails): per email 1/min and 10/day across
  artifacts, per artifact 100/day, per IP 30/day, 300/day service-wide (`too-many-requests`); they apply to
  this op only. The code mail goes out after commit; a send failure deletes the row and answers `mail-failed`.
- Code: `crypto/rand`, stored as hex HMAC-SHA256 of `codeId|code` with key = HMAC(session key,
  `artifact-share-guest-code`), 10 minutes, 5 attempts; a new code supersedes the open one for (artifact, email,
  browser). `verify_guest_code` only accepts the calling browser's code: unknown / foreign → `code-invalid`,
  wrong → `code-invalid` (the attempt commits), consumed / superseded / expired / out of attempts →
  `code-expired`.
- Verify, one transaction under the artifact row lock: consume the code, find or create the guest (an expired
  pending request is re-opened), bind the browser. An email denied on that artifact within 30 days gets
  `pending` with nothing created, bound or mailed. Approved → `granted` + canonical URL; otherwise `pending` and,
  after commit, the request mail to the source link's creator, else the v1 author, else nobody. The mail is
  claimed first (`notified_at` set by a conditional `UPDATE` under a service-wide advisory lock that also
  enforces 10 request mails per artifact per day) and the claim is released if the send fails, so the next successful verify retries it while the request
  is still pending.
- Share page: Allow (a pending request only; an expired one can only be denied) / Deny, Revoke guest (also
  consumes that email's open codes), Invite (a new email → invite mail; a pending one → approved + access mail;
  an approved one → nothing), Revoke all (one transaction: links, guests and pending requests revoked, never
  denied, so a swept requester may ask again at once; open codes consumed). Every guest decision,
  `create_share_link` and both code ops lock the artifact row first. Allow / Invite mail the guest after commit
  and succeed even when the send fails: `access_mailed_at` stays NULL, the row shows "mail not sent" and
  `resend_guest_mail` retries it.
- Invite code: every invite mail carries a single-use 10-char Crockford Base32 code (`XXXXX-XXXXX`, 7 days),
  stored in `share_guests.invite_code_hash` as hex HMAC (guest-code key) of `invite|guestId|code`, so a lookup
  compares it against each invited guest of the artifact; it is minted by a conditional `UPDATE` (approved, not
  denied or revoked, not yet redeemed) under the artifact lock after the decision commits and before the send;
  every resend before the redemption mints a new one, killing the old, and a resend after it sends the plain
  access mail. Only a colleague's invite of a new email mints a code (a resend: `invited_by` set); an invite that
  approves a pending request sends the access mail without a code, because the requester's browser is already
  bound. A successful email-code verify of an approved guest consumes an unredeemed invite. The mail button is the
  canonical URL + `#invite`, which opens the artifact gate on the code form (it wins over a pending email-code
  state); the user types the code (never submitted on load). `redeem_guest_invite` (`guestCaller` checks,
  in-memory per-IP token bucket `RATE_GUEST_INVITE_*`: burst 30, then 30/hour, per process; a request
  without an IP is not limited, like `edge.Limit`) binds the first browser in `share_guest_browsers`; expiry is
  checked against the DB clock. That browser may enter it again within the 30-day grant window (no binding is
  touched), while a used, expired or wrong code, a re-entry older than 30 days or an unknown artifact answers one
  neutral `invite-code-invalid`, and the page falls back to the email-code gate.
- Email input: trim + lowercase, `net/mail.ParseAddress` must give back the bare input, ASCII local part, domain
  through `idna.Lookup.ToASCII`, ≤254 chars (`invalid-email`); the ASCII form is stored, compared, limited, mailed
  and shown (a homograph shows as `xn--…`). `@MEMBER_DOMAIN` → `member-email`.
- Mail: `internal/mail`, `go:embed` html/template + text templates, fixed subjects, no title in the code mail.
  `MAIL_TRANSPORT`: `smtp` (STARTTLS, implicit TLS or plain), `ses` (`sesv2.SendEmail` with the default AWS
  credential chain, optionally assuming `SES_ROLE_ARN`) or `log`, which prints the mail and is refused with an
  https `BASE_URL`. Every send runs detached from the request context with a 15 s timeout, and its follow-up
  write (delete, release, mark mailed) gets a fresh one, so a send that used up its timeout still cleans up.

## Content limits

One HTML document per version, at most 20,000,000 UTF-8 bytes (`content-too-large`). Hosted Claude (claude.ai,
Desktop) caps a tool result at ~150,000 characters, so no MCP result carries a whole large document and none
sets `anthropic/maxResultSizeChars`: `get_artifact` returns at most 30,000 characters (code points, never
lines — minified one-line HTML is common) from `offset`, cut shorter when JSON escaping would push the result
past ~40,000 characters, with `totalChars`, `nextOffset` (null at the end) and `downloadUrl` for agents with a
shell. A continuation (`offset > 0`) must name the version (`version` or the URL's `?version=`), else
`invalid-input`, so a publish between slices never splices two versions. Only an offset-0 read counts as an MCP
view. `list_versions` pages newest first (`limit` default 50, at most 100 over MCP, `beforeVersion` /
`nextBeforeVersion`, an MCP page also cut at ~36,000 serialized characters); browser callers may pass any limit. A `version-conflict` carries the current version, its
author and time — never its content; the agent re-reads what it needs and retries, edits usually unchanged.

## Local run

1. `make run` starts Postgres from `docker-compose.yml` and the server on `http://localhost:8080` with
   `DEV_LOGIN=true`: `/auth/google` shows an email + name form instead of Google (any `@example.com` email); the
   binary refuses `DEV_LOGIN` with an https `BASE_URL`.
2. Claude Code: `claude mcp add --transport http artifact-share-local http://localhost:8080/mcp`, then `/mcp`
   → browser → dev form → consent → tools.
3. Guest test: Share → Create link, open the `/s#…` URL in a private window (no member session), click
   "Open document". Sign out (top bar) to switch roles in the same window.
4. Email guest test: open the artifact URL (or a used `/s` link) in a private window, enter any non-member
   address, read the code from the log (`MAIL_TRANSPORT=log`), then Allow it on the Share page.

Commands: `make build` (to `bin/artifact-share`), `make lint`, `make run`.
