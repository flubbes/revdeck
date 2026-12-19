# Security

Do not file a public issue with sensitive details. Use the repository's
**Security → Report a vulnerability** option when available. For a private
checkout, contact the owner through an established private channel. Include the
affected revision, impact and a minimal reproduction with dummy data only.

If a credential was exposed, revoke it at its issuer immediately. Notify the
maintainer privately with the affected commit or log location. Coordinate
removal from history, logs and artifacts before any publication.

Revdeck reads Forgejo or GitHub data using a token supplied at runtime. Use a
dedicated read-only token and verify the host before connecting. Treat terminal captures
and JSON exports as sensitive. They can contain private repository names,
usernames, pull request titles, URLs and errors.
