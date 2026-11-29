# Contributing to Coora Backend

Thank you for checking out `coora-backend`. By participating here, you agree to follow our [Code of Conduct](CODE_OF_CONDUCT.md).

## STACK 2026 Competition Window Policy

Coora Student Space is an active entry in **STACK 2026** (Case 1: Smarter Campus and Learning), organized by **GDGoC ITB**. In accordance with the competition's originality rules, substantive code and migration contributions during the competition window (November to December 2026) are limited to the 4 registered members of Team `0xAlpha`.

Issue reports are welcome anytime. External pull requests will only be considered after the Final Phase closes.

## Ground rules for team contributors

- Read [AGENTS.md](AGENTS.md) before editing code, and do not modify or delete `AGENTS.md` without explicit approval from `@0xMinomus`.
- Keep HTTP contracts synchronized across handlers, `api/openapi.yaml`, `ENDPOINT.md`, and `PROGRESS.md`.
- Record significant schema, security, or integration updates in `coora-knowledge` (`Memori/backend/`).
- Never commit `.env`, database connection strings with credentials, signing keys, or raw user data.
- Report security issues privately via [GitHub Private Vulnerability Reporting](https://github.com/0xMinomus/coora-backend/security/advisories/new), see [SECURITY.md](SECURITY.md).

## Local setup and checks

Requirements: Go `1.27+` and PostgreSQL `13+` (or a Supabase PostgreSQL database).

```sh
cp .env.example .env
make check
go test -race -count=1 ./...
```

Run `make help` to see migration, build, and deployment targets.
