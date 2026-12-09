# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: **Security → Report a vulnerability** on this repository. Do not open
a public issue or pull request for a security problem.

Include the affected endpoint or file, the steps to reproduce, and the impact you observed. You will get an answer
within a week.

## Supported versions

Only the latest commit on `master` is supported. Fixes are not backported.

## Scope

In scope: authentication and session handling, the MCP OAuth flow, access control between members, guests and
anonymous visitors, the `/raw` sandbox, guest codes and links, and anything that lets one user act as another.

Out of scope: denial of service through sheer request volume, missing hardening headers without a demonstrated
impact, and issues in a deployment's own proxy, mail or database configuration.
