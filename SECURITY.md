# Security

Report vulnerabilities privately through this repository's **Security → Report
a vulnerability** form. Do not open a public issue with sensitive details.

Include the affected revision, impact and a minimal reproduction with dummy
data only. Never include tokens, private repository names, usernames, pull
request titles, URLs or other sensitive workspace data.

If a credential was exposed, revoke it at its issuer immediately and notify
the maintainer privately with the affected commit or log location. Coordinate
removal from history, logs and artifacts before any publication.

Revdeck reads Forgejo or GitHub data using a token supplied at runtime. Use a
dedicated read-only token and verify the host before connecting. Treat terminal
captures and JSON exports as sensitive.
