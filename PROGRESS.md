# Backend Progress — Coora (`coora-backend`)

Terakhir diperbarui: 2026-11-20 · Penanggung jawab: Art · Acuan produk/teknis: `coora-knowledge` (`PRD.md`, `TRD.md`).

> File ini melacak status implementasi backend secara jujur (selesai vs sedang dikerjakan vs belum dimulai) agar aman bila sesi terpotong di tengah jalan.

## Keputusan Arsitektur Aktif (2026-11-20)
- **Bahasa & HTTP Framework**: Go (`gin-gonic/gin`)
- **Database**: Supabase PostgreSQL (**non Data API** — koneksi langsung PostgreSQL via **GORM** `gorm.io/gorm` + `gorm.io/driver/postgres` dengan `PreferSimpleProtocol` + migrasi SQL)
- **Autentikasi**: Custom auth di Go (email + password hash `bcrypt`, access JWT HS256 + refresh token tersimpan hash di DB; **bukan** Supabase Auth)
- **Real-time (TODO / Deferred — Non-Vercel)**: WebSocket hub & LiveKit voice token sudah di-scaffold secara kode, namun **ditandai TODO / bukan prioritas tahap awal** karena memerlukan host non-serverless (tidak bisa berjalan di Vercel serverless functions) dan setup server LiveKit terpisah.
- **Google Workspace Integration**: Adaptasi PoC `backend.bak/poc-google-embed` (OAuth scope `drive.file`, penyimpanan token per-user terenkripsi AES-256-GCM di DB, `files.create` & `permissions.create` + link file Docs/Sheets/Slides dengan `embed_url`, `preview_url`, `web_view_url`, serta alias `/auth/google/callback`).
- **AI (Final Day scope)**: *Belum diimplementasikan* (disisakan untuk Final Day sesuai roadmap).

---

## Sedang Dikerjakan (In Progress)
- Sinkronisasi hasil implementasi & uji live Notifikasi/Reminder otomatis + Check-in progres/hambatan ke `coora-backend` dan `coora-knowledge`.

---

## Sudah Diimplementasi & Terverifikasi (Done)
- [x] `PROGRESS.md`, `ENDPOINT.md`, `.env.example`, `go.mod`, `go.sum`
- [x] Skema SQL migrasi Supabase PostgreSQL (`000001_init` + `000002_notifications_and_checkins`) — **diterapkan ke Supabase PostgreSQL live via `DIRECT_URL` (`go run ./cmd/migrate`)**
- [x] Konfigurasi & DB GORM (`internal/config`, `internal/db`: dukungan `DATABASE_URL` transaction pooler `?pgbouncer=true` + `DIRECT_URL` untuk migrasi) — **terverifikasi koneksi live Supabase port 6543**
- [x] Modul Auth (`internal/auth`: register, login, refresh token rotation, logout, profile me, JWT middleware) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Workspace & Invitations (`internal/workspace`: CRUD workspace, isolasi member `403`, role owner/member, undangan bertoken hash) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Kanban Tasks (`internal/task`: CRUD task, filter status, move status/position, assignee validation, optimistic concurrency `version` `409`, cancel reminder saat selesai/ubah deadline) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Notifikasi & Pengingat Deadline Otomatis (`internal/notification`: pusat notifikasi read/unread, idempoten `dedup_key`, evaluasi deadline mendekati/terlambat, skip task `completed`, endpoint cron `X-Cron-Secret`) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Check-in Progres & Hambatan (`internal/checkin`: check-in progres 0–100% per tugas, flag blocker/needs_help, daftar blocker workspace, tindak lanjut & resolusi koordinator + notifikasi) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Chat & Schedule (`internal/chat`, `internal/schedule`: CRUD pesan/jadwal/reminder) — **unit test + live Supabase PostgreSQL lulus**
- [x] Modul Google Workspace OAuth & File Links (`internal/google`: HMAC state, AES-GCM encrypted tokens, `files.create` + `permissions.create`, link file existing dengan `embed_url` `/edit`, `preview_url` `/preview`, `web_view_url`) — **unit test mock + persistensi live Supabase PostgreSQL + status/URL OAuth terverifikasi**
- [x] Scaffold Real-time WebSocket Hub & LiveKit Token (`internal/realtime`: unit test lulus, **TODO** integrasi & hosting non-Vercel)
- [x] `Makefile` & Vercel Serverless entrypoint (`api/index.go`, `vercel.json`, `internal/server/app.go`) untuk deploy cepat REST API stateless ke Vercel
- [x] Seluruh unit test 9 paket (`gofmt`, `go vet ./...`, `go test -count=1 ./...`, `go build ./...`) dan `RUN_LIVE_DB_TEST=1` lulus

---

## TODO / Belum Dimulai / Belum Teruji Live (Pending / Known Gaps)
- **TODO Real-time & Hosting Non-Vercel**: Deploy ke host stateful (VPS/Cloud Run/Railway/Fly.io) + hubungkan LiveKit server nyata untuk mengaktifkan WebSocket & voice room (Vercel tidak mendukung stateful WS/SFU).
- **Google OAuth Live Browser Test**: Uji klik login Google → `/auth/google/callback` → `POST /workspaces/:id/google/files` ke Drive API nyata lewat browser.
- **Kebersihan skema lama**: Putuskan apakah `schedule_availabilities` (sisa sebelum PR #11 menolak voting jadwal) dihapus pada migrasi berikutnya.
- **Paket Final (`Final 1`–`Final 3`)**: AI ringkasan rapat, template proyek kuliah, ekspor PDF/CSV sengaja ditahan untuk Final Day.
- E2E dengan Flutter Web (`coora-frontend`).
