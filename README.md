<p align="center">
  <img src="docs/coora-banner.png" alt="Coora Student Space Backend" width="760" />
</p>

<h3 align="center">Go REST API, WebSocket hub, and Supabase PostgreSQL backend powering Coora Student Space.</h3>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache_2.0-green.svg" alt="License: Apache-2.0" /></a>
  <img src="https://img.shields.io/badge/go-1.27%2B-00ADD8.svg" alt="Go 1.27+" />
  <img src="https://img.shields.io/badge/postgres-Supabase-3ECF8E.svg" alt="Supabase PostgreSQL" />
  <a href="#live-database-proof"><img src="https://img.shields.io/badge/registered_accounts-382_live-0EA5E9.svg" alt="382 Registered Accounts" /></a>
  <img src="https://img.shields.io/badge/openapi-0.4.1_(81_ops)-6BA539.svg" alt="OpenAPI 0.4.1 (81 operations)" />
  <img src="https://img.shields.io/badge/tests-12_Go_packages_(race)-brightgreen.svg" alt="12 Go packages pass -race" />
  <a href="#stack-2026-and-team-0xalpha"><img src="https://img.shields.io/badge/GDGoC_ITB-STACK_2026_Semifinalist-2563EB.svg" alt="GDGoC ITB STACK 2026 Semifinalist" /></a>
</p>

<p align="center">
  <a href="https://api.coora.tech/api/v1/health"><strong>Live Health Check</strong></a>
  ·
  <a href="https://www.coora.tech">Live Web App</a>
  ·
  <a href="ENDPOINT.md">API Endpoints</a>
  ·
  <a href="api/openapi.yaml">OpenAPI Spec</a>
  ·
  <a href="https://github.com/0xMinomus/coora-frontend">Frontend Repo</a>
  ·
  <a href="https://github.com/0xMinomus/coora-knowledge">Knowledge Vault</a>
</p>

---

## Table of contents

- [About](#about)
- [STACK 2026 and Team 0xAlpha](#stack-2026-and-team-0xalpha)
- [Live Database Proof](#live-database-proof)
- [Core capabilities](#core-capabilities)
- [Tech stack](#tech-stack)
- [Getting started](#getting-started)
  - [Prerequisites](#prerequisites)
  - [Environment variables](#environment-variables)
  - [Run migrations and server](#run-migrations-and-server)
  - [Makefile targets](#makefile-targets)
- [Deployment](#deployment)
  - [Stateful server (Azure VM / Docker)](#stateful-server-azure-vm--docker)
  - [Stateless REST option (Vercel Go Serverless)](#stateless-rest-option-vercel-go-serverless)
- [Verification and Known Limitations](#verification-and-known-limitations)
- [Project structure](#project-structure)
- [Provenance and AI Disclosure](#provenance-and-ai-disclosure)
- [Code of Conduct](#code-of-conduct)
- [Security](#security)
- [License](#license)

## About

`coora-backend` is the server powering [Coora Student Space](https://www.coora.tech). It serves `81` REST and real-time operations across `61` API paths (`OpenAPI 0.4.1`), manages `24` normalized PostgreSQL tables across SQL migrations `000001` through `000009`, issues one-time WebSocket tickets, mints LiveKit room tokens, and handles encrypted Google Workspace `drive.file` tokens.

| Repository | Role | Live Endpoint |
|---|---|---|
| [coora-frontend](https://github.com/0xMinomus/coora-frontend) | Flutter Web + WASM client | `https://www.coora.tech` |
| **coora-backend** (this repo) | Go HTTP + WebSocket API + SQL migrations | `https://api.coora.tech` |
| [coora-knowledge](https://github.com/0xMinomus/coora-knowledge) | Shared PRD, TRD, roadmap, and memory vault | Private / GitHub Vault |

For team contributors: read [AGENTS.md](AGENTS.md) before editing code, and do not modify or remove `AGENTS.md` without explicit approval from `@0xMinomus`.

## STACK 2026 and Team 0xAlpha

Coora was created for **STACK 2026** (Case 1: Smarter Campus and Learning), organized by **Google Developer Groups on Campus, Institut Teknologi Bandung (GDGoC ITB)**. We thank the GDGoC ITB committee and mentors for organizing the competition and encouraging verifiable, honest engineering documentation.

| Member | GitHub | Role |
|---|---|---|
| I Komang Andika Putra | `@0xMinomus` | Leader / Product Manager |
| A.A. Anggra Krishna Dananjaya | `@NeffexRa` | UI/UX and Frontend |
| Art Darrell Ridel Rumagit | `@adrr-dev` | Backend and Database |
| Kadek Sabda Abilian | - | QA and UX |

### Scope boundary: Semifinal vs Final Day

- **Built and Running at Semifinal:** Google-only OAuth sign-in, HS256 JWT + hashed refresh tokens, workspaces and invite links, paginated member lists, Kanban tasks with progress/blockers and check-ins, WebSocket real-time chat + multipart file/voice-note uploads, Calendar schedules + Availability `FR-19`, encrypted `drive.file` integration, LiveKit voice tokens, Web Push with SSRF guard, and self-service email-confirmed account deletion.
- **Planned for Final Day (19 December 2026, Not Built Yet):**
  1. Server-side Gemini audio-room summarization and task delegation (consent-gated temporary LiveKit audio buffer deleted after processing, 60 min/user/day free cap, ID/EN structured output).
  2. LiveKit camera toggle and screen/window/tab sharing permissions (no video recording).
  3. Persistence endpoints for Google Forms/Keep/Colab links plus workspace notepad and drawing canvas storage in PostgreSQL.

## Live Database Proof

Direct Supabase PostgreSQL query captured at `2026-11-30 00:06 WITA` (archived identically as [19_Live_DB_Aggregate_Snapshot.jpg](https://drive.google.com/file/d/1GSLH2XDq0W08hIcj3gD82PB-VDPrDKUG/view)) confirming **382 registered accounts** (`350+` milestone exceeded, `373` active non-deleted accounts):

<p align="center">
  <img src="docs/live-db-snapshot.jpg" alt="Supabase SQL live aggregate snapshot showing 382 registered accounts" width="900" />
</p>

| Metric | Total (`2026-11-30 00:06 WITA`) |
|---|---|
| Registered accounts (total) | `382` |
| Active accounts (not deleted) | `373` |
| Workspaces created | `152` |
| Workspace memberships | `381` |
| Kanban tasks created | `199` |
| Task check-ins logged | `61` |
| Chat messages sent | `354` |
| Voice notes + chat attachments | `13` |
| Calendar schedules and availability slots | `76` |
| Google Docs/Sheets/Slides linked | `75` |
| Voice room sessions | `78` |

Note: these live production database rows reflect activity from our public usability testing window (`27-29 Nov 2026`) on dummy test workspaces alongside internal team QA sessions.

## Core capabilities

- **Google-Only Auth and Session Hygiene (`internal/auth/`):** Password auth is disabled (`ALLOW_PASSWORD_AUTH=false`), and retired OAuth shortcut routes return `410`. Access uses HS256 JWTs paired with PostgreSQL-hashed refresh tokens and single-use WebSocket tickets.
- **Workspaces and Paged Members (`internal/workspace/`):** Workspace creation, invite tokens, role ownership (`owner`/`member`), and paginated member endpoints for larger classes and student organizations.
- **Kanban Tasks and Check-ins (`internal/task/`, `internal/checkin/`):** Full CRUD for tasks, `Not started`/`In progress`/`Completed` transitions, percentage progress, `Problem` flags, deadlines, and team check-in feeds.
- **Real-time Hub and Media (`internal/realtime/`, `internal/chat/`):** Per-workspace WebSocket hub carrying chat messages, typing/voice presence, and synchronized YouTube Music Jam state (`jam.state`, `jam.sync`), plus LiveKit token signing for voice audio.
- **Calendar and Availability `FR-19` (`internal/schedule/`):** Group schedules (`POST/PATCH/DELETE`), cross-workspace user schedules (`GET /api/v1/me/schedules`), and member availability slots (`GET/POST/DELETE /workspaces/:id/availabilities`).
- **Google Workspace Links (`internal/google/`):** Minimal `drive.file` OAuth linking Docs, Sheets, and Slides URLs in `google_file_links` without duplicating Google document content into Coora storage. Tokens are encrypted at rest with AES-256-GCM (`TOKEN_ENCRYPTION_KEY`).
- **Notifications and Web Push (`internal/notification/`, `internal/webpush/`):** In-app notification feed, reminder cron endpoint (`POST /api/v1/internal/reminders/process` gated by `X-Cron-Secret`), and VAPID Web Push delivery with strict anti-SSRF IP validation (`127.0.0.0/8`, `169.254.0.0/16`, `100.64.0.0/10`, RFC1918 ranges blocked).
- **Privacy and Account Deletion:** Self-service deletion revokes active sessions, memberships, and OAuth tokens, replacing identifying profile fields with `"Deleted Account"` so shared group task histories stay intact.

## Tech stack

| Component | Technology |
|---|---|
| Language and HTTP | Go `1.27+`, `gin-gonic/gin`, `golang.org/x/net/websocket` |
| Database and ORM | Supabase PostgreSQL (direct `pgx/v5` + `gorm.io/gorm`, supporting transaction pooler via `DB_SIMPLE_PROTOCOL=true` + `PreferSimpleProtocol`, not Data API) |
| Auth and Crypto | Google OAuth2 / ID token (`drive.file`), `golang-jwt/jwt/v5` (HS256), AES-256-GCM token encryption |
| Real-time Audio | LiveKit Cloud (`LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`) |
| Machine Contract | OpenAPI 3 specification in [api/openapi.yaml](api/openapi.yaml), human guide in [ENDPOINT.md](ENDPOINT.md) |
| Production Host | Azure VM running `cmd/api` behind Caddy HTTPS/WSS (`https://api.coora.tech`) |

## Getting started

### Prerequisites

- Go `1.27+`
- PostgreSQL `13+` (or a Supabase PostgreSQL project with both transaction-pooler `DATABASE_URL` and session/direct `DIRECT_URL`)

### Environment variables

Copy the template and fill in local credentials (`.env` is gitignored and must never be committed):

```sh
cp .env.example .env
```

Required production secrets include `DATABASE_URL`, `DIRECT_URL`, `JWT_SECRET`, `TOKEN_ENCRYPTION_KEY` (32-byte hex/base64), `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`, and `CRON_SECRET`. See [.env.example](.env.example) for exact variable names.

### Run migrations and server

Apply SQL migrations `000001` through `000009` and launch the HTTP + WebSocket server:

```sh
go run ./cmd/migrate
go run ./cmd/api
# Or combine migration and startup:
go run ./cmd/api -migrate
```

### Makefile targets

```sh
make help       # List all available Makefile targets
make migrate    # Apply SQL migrations to DIRECT_URL
make run        # Start local Go HTTP + WebSocket server
make check      # Check gofmt formatting, go vet, unit tests, and build
make test       # Run unit tests (in-memory and mocks)
make test-live  # Run end-to-end smoke test against live Supabase PostgreSQL (.env)
```

## Deployment

### Stateful server (Azure VM / Docker)

Running `cmd/api` in a stateful process keeps REST endpoints, WebSocket rooms, and LiveKit token signing active together:

- **Live production:** Runs 24/7 on an Azure VM bound to loopback (`HOST=127.0.0.1`) behind Caddy HTTPS/WSS at `https://api.coora.tech` (internal port `8080` closed externally).
- **Container option:** Deploy [Dockerfile](Dockerfile) to any container platform (VPS, Cloud Run, Railway, Render, Fly.io) with `AUTO_MIGRATE=true` and all environment variables from [.env.example](.env.example).

### Stateless REST option (Vercel Go Serverless)

[api/index.go](api/index.go) and [vercel.json](vercel.json) allow stateless REST endpoints (`/api/v1/*` and `/auth/google/callback`) to run on Vercel serverless (`make vercel-deploy`). WebSocket rooms require a stateful host as described above.

## Verification and Known Limitations

- **All 12 Go packages verified:** `go vet ./...` and `go test -race -count=1 ./...` pass across every package (`auth`, `chat`, `checkin`, `config`, `db`, `google`, `home`, `httputil`, `notification`, `realtime`, `schedule`, `server`, `task`, `webpush`, `workspace`).
- **Live DB and HTTP checks verified:** `RUN_LIVE_DB_TEST=1 TestLiveSupabaseSmoke` passes against Supabase PostgreSQL, and live probes on `https://api.coora.tech` confirm `/api/v1/health` (`200`), `/auth/login` (`403`), `/auth/google/url` (`410`), `/auth/google/start` (`302`), and `/internal/reminders/process` auth guards.
- **Voice storage caveat:** Voice audio streams are handled by LiveKit WebRTC and are not recorded to PostgreSQL (`voice_participants` tracks transient active presence only).
- **Google Drive probe limitation:** `google_file_links` persists validated link metadata. Live server-side HTTP 404 verification of forged syntactically valid Drive IDs is not yet implemented on the backend.

## Project structure

```text
coora-backend/
├── api/
│   ├── index.go             # Vercel Go serverless entrypoint (stateless REST)
│   └── openapi.yaml         # OpenAPI 0.4.1 contract (81 operations, 61 paths)
├── cmd/
│   ├── api/                 # Stateful HTTP + WebSocket server entrypoint
│   └── migrate/             # CLI SQL migration runner
├── docs/
│   ├── coora-banner.png     # Repository hero banner
│   └── live-db-snapshot.jpg # Supabase SQL aggregate proof (382 accounts)
├── internal/
│   ├── auth/                # Google OAuth2/PKCE, HS256 JWT, refresh tokens, ws-ticket
│   ├── chat/                # Chat messages, multipart attachments, voice notes
│   ├── checkin/             # Team check-ins
│   ├── config/              # Typed env configuration
│   ├── db/                  # Database connection pool + simple protocol support
│   ├── google/              # drive.file OAuth + AES-256-GCM encrypted token storage
│   ├── home/                # Cross-workspace summary aggregation
│   ├── httputil/            # Shared HTTP helpers and error responses
│   ├── notification/        # In-app notifications and reminder cron worker
│   ├── realtime/            # WebSocket hub and LiveKit room token signer
│   ├── schedule/            # Schedules and Availability FR-19 intersection
│   ├── server/              # Gin router, middleware, live DB smoke tests
│   ├── task/                # Kanban tasks, progress, problem flags
│   ├── webpush/             # VAPID push delivery + SSRF IP filter
│   └── workspace/           # Workspaces, invites, paginated member management
├── migrations/              # SQL up/down migrations 000001 through 000009 (24 tables)
├── references/              # Read-only competition PDFs verified by SHA256SUMS
├── CODE_OF_CONDUCT.md
├── Dockerfile
├── ENDPOINT.md              # Human-readable endpoint contract
├── LICENSE                  # Apache License 2.0
├── Makefile
├── NOTICE
├── PROGRESS.md
├── SECURITY.md
├── go.mod
└── vercel.json
```

## Provenance and AI Disclosure

- **Human leads:** Art Darrell Ridel Rumagit (`@adrr-dev`, schema design, Go service implementation, SQL migrations, security remediation, and Azure VM deployment) and I Komang Andika Putra (`@0xMinomus`, product scope, stack decisions, architecture and deployment review).
- **AI assistance disclosure (per STACK 2026 rules):**
  - **OpenAI Codex:** Assisted with initial repository scaffolding, instruction setup, and bootstrap documentation on 19 November 2026.
  - **Antigravity / AI Coding Assistant (Google Deepmind):** Assisted with iterative Go handler/repository authoring, SQL migrations `000001` through `000009`, security fixes (`BE-01` through `BE-09`, anti-SSRF Web Push, PKCE/ticket auth), unit tests (`internal/*/*_test.go`), and synchronization of `ENDPOINT.md` and `api/openapi.yaml`.
- **Human verification:** Team members reviewed, formatted (`gofmt`), vetted (`go vet`), race-tested (`go test -race -count=1 ./...`), compiled (`coora-api`), and verified live deployment on Azure VM. Full commit history is inspectable via `git log`.

## Code of Conduct

This repository follows our [Code of Conduct](CODE_OF_CONDUCT.md).

## Security

See [SECURITY.md](SECURITY.md) for server security architecture and private vulnerability reporting via GitHub Security Advisories.

## License

Licensed under the Apache License, Version 2.0 (see [LICENSE](LICENSE) and [NOTICE](NOTICE)). Built with appreciation for GDGoC ITB STACK 2026.
