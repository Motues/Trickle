# Security policy

## Supported versions

Security fixes are applied to the latest release and to `main`. Older image
tags are not maintained.

## Reporting a vulnerability

Please do **not** open a public issue for a security problem. Use GitHub's
private vulnerability reporting:

<https://github.com/Motues/Trickle/security/advisories/new>

Include the affected version, a description of the impact, and reproduction
steps if possible. You should receive an initial response within a few days.

## Deployment notes

- Put Trickle behind HTTPS before exposing it to the internet, and set
  `TRICKLE_COOKIE_SECURE=true`.
- Keep the SQLite database on a local disk. Do not place it on NFS or SMB.
- Only trust `X-Forwarded-For` from proxies you control. The default trusted
  ranges are loopback and private networks; narrow `TRICKLE_TRUSTED_PROXIES`
  when your topology allows it.
- Treat `TRICKLE_SECRET`, the database, and backups as sensitive: they contain
  user password hashes, analytics data, and dashboard session rows.
- Dashboard sessions are revocable server-side: each cookie names a row in
  `auth_session` in SQLite. Signing out, **Account settings → Sign out of all
  devices** (`POST /api/auth/logout-all`), and changing the password or
  username revoke the stored session(s). Revocation is persisted, so it
  survives restarts and a copied cookie stops working immediately. Restoring
  an older database backup also restores the session state from that backup,
  including sessions revoked after it was taken.
- Run one instance per database. Trickle is designed for a single writer and
  does not support horizontal scaling.
- Failed logins are throttled per client address and, as a backstop, globally.
  A sustained attack can therefore lock dashboard logins for up to five minutes
  at a time; that is deliberate, and the counters reset on restart.
- The public collection endpoints are throttled per address and capped in
  concurrency. Tune `TRICKLE_INGEST_RATE_PER_MIN`, `TRICKLE_INGEST_BURST`, and
  `TRICKLE_MAX_INFLIGHT` if a busy shared egress address is being limited.
