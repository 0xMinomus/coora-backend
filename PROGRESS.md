# Backend Progress — Coora (`coora-backend`)

Terakhir diperbarui: 2026-11-21 · Penanggung jawab: Art · Acuan produk/teknis: `coora-knowledge` (`PRD.md`, `TRD.md`).

> File ini melacak status implementasi backend secara jujur (selesai vs sedang dikerjakan vs belum dimulai) agar aman bila sesi terpotong di tengah jalan.

## Keputusan Arsitektur Aktif (2026-11-21)
- **Bahasa & HTTP Framework**: Go (`gin-gonic/gin`)
- **Database**: Supabase PostgreSQL (**non Data API** — koneksi langsung PostgreSQL via **GORM** `gorm.io/gorm` + `gorm.io/driver/postgres` dengan `PreferSimpleProtocol` + migrasi SQL `000001`–`000004`)
- **Autentikasi**: **Google Sign-In only** (`POST /api/v1/auth/google` ID token + OAuth2 redirect `GET /api/v1/auth/google/start|url` → `/auth/google/callback` → `POST /api/v1/auth/google/exchange`) dengan access JWT HS256 + refresh token tersimpan hash di DB (**bukan** Supabase Auth). `ALLOW_PASSWORD_AUTH=false` menonaktifkan `/auth/register` dan `/auth/login` (`403 auth_method_disabled`).
- **Real-time (Code Ready for Stateful Host)**: WebSocket hub (`ws.connected`, `presence.updated`, broadcast per workspace, `GET .../ws/online`) & LiveKit voice (`voice/token`, `voice/leave`, `voice/end`, `voice/active`, tabel `voice_participants`) sudah teruji E2E via real TCP WebSocket + multi-user join/leave test, serta dikemas dengan `Dockerfile` & `AUTO_MIGRATE=true` agar langsung berjalan saat di-host di Railway/Render/Fly.io/Cloud Run/VPS (Vercel hanya untuk REST stateless).
- **Google Workspace Integration**: Adaptasi PoC `backend.bak/poc-google-embed` (OAuth scope `drive.file`, penyimpanan token per-user terenkripsi AES-256-GCM di DB, `files.create` & `permissions.create` + link file Docs/Sheets/Slides dengan `embed_url`, `preview_url`, `web_view_url`, serta alias `/auth/google/callback` bersama untuk login & Drive connect).
- **AI (Final Day scope)**: *Belum diimplementasikan* (ditunda sampai diminta khusus / mendekati Final Day).

---

## Sedang Dikerjakan (In Progress)
- Diskusi pemilihan hosting stateful & kredensial layanan eksternal (LiveKit Cloud / Google OAuth redirect produksi) setelah login Google selesai diverifikasi.

---

## Sudah Diimplementasi & Terverifikasi (Done)
- [x] `PROGRESS.md`, `ENDPOINT.md`, `.env.example`, `go.mod`, `go.sum`
- [x] Skema SQL migrasi Supabase PostgreSQL (`000001_init`, `000002_notifications_and_checkins`, `000003_voice_participants`, `000004_google_auth`) — **diterapkan ke Supabase PostgreSQL live via `DIRECT_URL` (`go run ./cmd/migrate`)**
- [x] Konfigurasi & DB GORM (`internal/config`, `internal/db`: dukungan `DATABASE_URL` transaction pooler `?pgbouncer=true` + `DIRECT_URL` untuk migrasi) — **terverifikasi koneksi live Supabase port 6543**
- [x] Modul Auth Google-Only (`internal/auth`: `POST /auth/google` ID token, `GET /auth/google/start|url`, callback `/auth/google/callback`, `POST /auth/google/exchange`, `ALLOW_PASSWORD_AUTH=false`, refresh token rotation, logout, profile me, JWT middleware) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Workspace & Invitations (`internal/workspace`: CRUD workspace, isolasi member `403`, role owner/member, undangan bertoken hash) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Kanban Tasks (`internal/task`: CRUD task, filter status, move status/position, assignee validation, optimistic concurrency `version` `409`, cancel reminder saat selesai/ubah deadline) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Notifikasi & Pengingat Deadline Otomatis (`internal/notification`: pusat notifikasi read/unread, idempoten `dedup_key`, evaluasi deadline mendekati/terlambat, skip task `completed`, endpoint cron `X-Cron-Secret`) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Check-in Progres & Hambatan (`internal/checkin`: check-in progres 0–100% per tugas, flag blocker/needs_help, daftar blocker workspace, tindak lanjut & resolusi koordinator + notifikasi) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Chat & Schedule (`internal/chat`, `internal/schedule`: CRUD pesan/jadwal/reminder) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Google Workspace OAuth & File Links (`internal/google`: HMAC state, AES-GCM encrypted tokens, `files.create` + `permissions.create`, link file existing dengan `embed_url` `/edit`, `preview_url` `/preview`, `web_view_url`) — **unit test mock + persistensi live Supabase PostgreSQL + status/URL OAuth terverifikasi**
- [x] Modul Real-time WebSocket Hub & LiveKit Voice (`internal/realtime`: real TCP WebSocket upgrade + `ws.connected` + `presence.updated` + multi-user `voice/token` & `voice/leave`, `Dockerfile` + `AUTO_MIGRATE=true`) — **unit & E2E TCP WebSocket test lulus**
- [x] `Makefile` & Vercel Serverless entrypoint (`api/index.go`, `vercel.json`, `internal/server/app.go`) untuk deploy cepat REST API stateless ke Vercel
- [x] Seluruh unit test 9 paket (`gofmt`, `go vet ./...`, `go test -count=1 ./...`, `go build ./...`) dan `RUN_LIVE_DB_TEST=1` lulus

---

## TODO / Keputusan Terbuka & Belum Teruji Live (Pending / Known Gaps)
- **Terselesaikan (21 Nov 2026)**: Login Google-only (`F-01`) sudah diimplementasikan dan `ALLOW_PASSWORD_AUTH=false` aktif secara default.
- **Konflik/Keputusan tersisa dari Frontend UI Design (`ba50c49`)**:
  - **Endpoint Agregasi Beranda (`F-03 Beranda`)**: Frontend meminta endpoint lintas workspace untuk *Tugasmu*, *Jadwal terdekat* (plus voice aktif), *Butuh perhatian*, dan progres % per workspace.
- **Hosting Stateful + Kredensial LiveKit Nyata**: Pilih host stateful (`Dockerfile` sudah siap) dan isi `LIVEKIT_URL`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET` (mis. LiveKit Cloud) agar voice room aktif di produksi.
- **Google OAuth Live Browser Test**: Uji klik login Google → `/auth/google/callback` → `POST /api/v1/auth/google/exchange` serta `POST /workspaces/:id/google/files` ke Google API nyata lewat browser.
- **Kebersihan skema lama**: Putuskan apakah `schedule_availabilities` (sisa sebelum PR #11 menolak voting jadwal) dihapus pada migrasi berikutnya.
- **Paket Final (`Final 1`–`Final 3`)**: AI ringkasan rapat, template proyek kuliah, ekspor PDF/CSV sengaja ditahan untuk Final Day.
- E2E dengan Flutter Web (`coora-frontend`).
