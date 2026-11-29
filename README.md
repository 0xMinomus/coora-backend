# Coora — Backend Go + Supabase PostgreSQL

Tim 0xAlpha · STACK 2026 · Semifinal · Penanggung jawab: Art.
Acuan produk/arsitektur: repository `0xMinomus/coora-knowledge` (`PRD.md`, `TRD.md`), pelacakan progres di [PROGRESS.md](PROGRESS.md), dan handoff API di [ENDPOINT.md](ENDPOINT.md).

Baca [AGENTS.md](AGENTS.md) sebelum pekerjaan apa pun. `AGENTS.md` tidak boleh diedit/dihapus tanpa izin eksplisit Andika.

## Prasyarat & Stack

- **Go**: `1.27+` (`gin-gonic/gin`, `gorm.io/gorm`, `gorm.io/driver/postgres`, `golang-jwt/jwt/v5`, `golang.org/x/crypto`, `golang.org/x/net/websocket`)
- **Database**: Supabase PostgreSQL (**koneksi PostgreSQL langsung via GORM / non Data API**, mendukung transaction pooler lewat `DB_SIMPLE_PROTOCOL=true` + `PreferSimpleProtocol`)
- **Auth**: Google Sign-In only (`POST /api/v1/auth/google` ID token & OAuth2 redirect + `/auth/google/exchange`, `ALLOW_PASSWORD_AUTH=false`) dengan access JWT HS256 + refresh token tersimpan hash di PostgreSQL; bukan Supabase Auth
- **Real-time**: WebSocket per workspace + LiveKit token signer untuk voice rooms
- **Google Workspace**: OAuth scope `drive.file` dengan penyimpanan token per-user terenkripsi AES-256-GCM

## Setup, Migrasi & Menjalankan

1. Salin konfigurasi contoh dan isi variabel rahasia lokal (`.env` tidak di-commit):

```sh
cp .env.example .env
```

2. Terapkan migrasi SQL ke Supabase PostgreSQL (atau PostgreSQL lokal):

```sh
go run ./cmd/migrate
```

3. Jalankan server API (bisa menambahkan `-migrate` untuk menjalankan migrasi otomatis saat startup):

```sh
go run ./cmd/api
# atau:
go run ./cmd/api -migrate
```

## Pemeriksaan & Build (`Makefile`)

```sh
make help       # daftar target tersedia
make migrate    # terapkan migrasi SQL ke DIRECT_URL
make run        # jalankan server Go lokal
make check      # gofmt check, go vet, unit tests, go build
make test-live  # jalankan smoke test end-to-end ke Supabase (.env)
```

## Deploy ke Server Stateful (`Dockerfile` — REST + WebSocket + LiveKit)

Untuk menjalankan seluruh fitur termasuk **WebSocket** dan **LiveKit Voice** dalam satu server:

1. Deploy langsung dengan [Dockerfile](Dockerfile) (kompatibel dengan Railway, Render, Fly.io, Cloud Run, atau VPS).
2. Set `AUTO_MIGRATE=true` (atau jalankan `make migrate` sebelum start), `DATABASE_URL` / `DIRECT_URL`, `JWT_SECRET`, `TOKEN_ENCRYPTION_KEY`, `CORS_ALLOWED_ORIGINS`, `LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`, serta kredensial Google OAuth.

## Deploy ke Vercel (REST API Stateless saja)

Repo menyediakan entrypoint Go Serverless di [api/index.go](api/index.go) dan [vercel.json](vercel.json) agar endpoint REST (`/api/v1/*` dan `/auth/google/callback`) dapat langsung di-deploy ke Vercel:

1. Set seluruh env dari `.env.example` di **Vercel Project → Settings → Environment Variables** (`DATABASE_URL`, `JWT_SECRET`, `TOKEN_ENCRYPTION_KEY`, `CORS_ALLOWED_ORIGINS`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, dan sesuaikan `GOOGLE_REDIRECT_URL` ke domain Vercel Anda).
2. Jalankan `vercel --prod` (atau `make vercel-deploy`), atau hubungkan repo ke Vercel.
3. **Catatan**: WebSocket (`/api/v1/workspaces/:id/ws`) dan LiveKit voice rooms tidak berjalan di Vercel serverless — untuk fitur real-time nanti jalankan `cmd/api/main.go` di host stateful (Railway/Render/Fly.io/VPS) beserta LiveKit Cloud.

## Konfigurasi Environment

Lihat [.env.example](.env.example). Variabel sensitif (`DATABASE_URL`, `JWT_SECRET`, `TOKEN_ENCRYPTION_KEY`, `LIVEKIT_API_SECRET`, `GOOGLE_CLIENT_SECRET`) hanya boleh disimpan di server/environment, bukan di repo atau client.

## Supported Environment & Known Limitations

- **Supported environment**: Linux/macOS/Windows dengan Go 1.27+ dan PostgreSQL 13+ / Supabase PostgreSQL (`DATABASE_URL` transaction pooler + `DIRECT_URL` session pooler untuk migrasi).
- **Known limitations saat ini**:
  - **Host Produksi Aktif**: Server Go (`cmd/api`) berjalan 24/7 di Windows Azure VM (`https://api.coora.tech`, `HOST=127.0.0.1` di balik Caddy HTTPS/WSS) sehingga REST + WebSocket + LiveKit aktif bersama; `Dockerfile` dan konfigurasi Vercel REST tetap tersedia sebagai opsi tambahan.
  - **Status Verifikasi**: Koneksi live Supabase PostgreSQL (`RUN_LIVE_DB_TEST=1` `TestLiveSupabaseSmoke`), endpoint HTTPS Azure VM (`/api/v1/health`, `/auth/login` `403`, `/auth/google/url` `410`, `/auth/google/start` `302`, `/internal/reminders/process` `200`), serta seluruh 12 package unit/race test (`go test -race -count=1 ./...`) sudah terverifikasi lulus.
  - Fitur AI Gemini & paket Final Day (`Final 1`–`Final 2`) sengaja belum diimplementasikan (disiapkan untuk tahap Final Day).
  - **Dokumentasi & Kontrak Mesin**: Lihat [ENDPOINT.md](ENDPOINT.md), [PROGRESS.md](PROGRESS.md), [api/openapi.yaml](api/openapi.yaml), dan salinan cerminnya di `0xMinomus/coora-knowledge` (`Memori/backend/`).
- **Kebijakan privasi & penyimpanan saat ini**: Audio voice room bersifat stream WebRTC (LiveKit) dan **tidak pernah disimpan** ke PostgreSQL (`voice_participants` hanya menyimpan keikutsertaan aktif sementara); file Google Docs/Sheets/Slides tetap disimpan di Google Drive pengguna (`google_file_links` hanya menyimpan tautan/metadata); token OAuth di DB dienkripsi AES-256-GCM (`TOKEN_ENCRYPTION_KEY`).

## PDF acuan

`references/0xAlpha_Abstract.pdf` dan `references/Handbook STACK 2026.pdf` adalah snapshot read-only yang sama dengan vault; lihat `references/SHA256SUMS`.

## Provenance

- **Penanggung jawab manusia**: Art Darrell Ridel Rumagit (desain skema & implementasi backend Go + PostgreSQL + deployment Azure VM) dan I Komang Andika Putra (PM, penetapan scope/stack, review arsitektur & deployment).
- **Deklarasi bantuan AI (sesuai aturan *Handbook STACK 2026*)**:
  - **OpenAI Codex**: membantu pembuatan scaffold awal repository `coora-backend`, struktur instruksi, serta dokumentasi bootstrap pada 19 November 2026.
  - **Antigravity / AI Coding Assistant (Google Deepmind)**: membantu implementasi iteratif handler/repository Go, migrasi SQL `000001`–`000009` (24 tabel), remediasi audit keamanan (`BE-01`–`BE-09`, anti-SSRF Web Push, PKCE/ticket OAuth), penulisan unit test (`internal/*/*_test.go`), serta sinkronisasi kontrak `ENDPOINT.md` & `api/openapi.yaml`.
- **Verifikasi manusia & acuan**: Seluruh keluaran AI ditinjau, diformat (`gofmt`), diperiksa (`go vet`), diuji (`go test -race -count=1 ./...`), dan dikompilasi ulang menjadi biner produksi `bin/coora-api.exe` oleh tim manusia. Riwayat commit penuh dapat ditelusuri lewat `git log` pada `0xMinomus/coora-backend`.
