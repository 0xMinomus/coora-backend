# Security Policy

## Supported versions

Coora Backend (`coora-backend`) is developed on `main` alongside the `coora-semifinal` competition snapshot. Only the latest commit on `main` and the active Semifinal tag receive security fixes.

## How security and data handling work here

- **Google-only sign-in:** Password authentication is disabled by default (`ALLOW_PASSWORD_AUTH=false`), and retired OAuth shortcut endpoints return `410`. Sessions issue HS256 JWT access tokens backed by hashed refresh tokens in PostgreSQL.
- **Encrypted Google Workspace tokens:** Integration uses the minimal `drive.file` scope. User OAuth refresh and access tokens are encrypted at rest with AES-256-GCM using `TOKEN_ENCRYPTION_KEY`.
- **Voice and file minimization:** Voice rooms stream WebRTC audio via LiveKit and are not recorded to PostgreSQL. Google Docs, Sheets, and Slides contents remain in the user's own Google Drive rather than duplicating document bodies into Coora storage.
- **Web Push SSRF guard:** Outbound push delivery validates endpoints and blocks loopback, link-local (`169.254.0.0/16`), and private/CGNAT IP ranges (`internal/webpush/webpush.go`).
- **Self-service account deletion:** Email-confirmed account deletion revokes active sessions, memberships, and Google tokens while anonymizing personal profile fields so shared team tasks remain intact.
- **Secret management:** Production secrets (`DATABASE_URL`, `DIRECT_URL`, `JWT_SECRET`, `TOKEN_ENCRYPTION_KEY`, `LIVEKIT_API_SECRET`, `GOOGLE_CLIENT_SECRET`, `CRON_SECRET`) live solely in server environment variables and are never committed to Git.

## Reporting a vulnerability

Please do not open a public issue for suspected security vulnerabilities. Use [GitHub Private Vulnerability Reporting](https://github.com/0xMinomus/coora-backend/security/advisories/new) so details remain private until patched.
