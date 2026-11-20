# Backend Progress — Coora (`coora-backend`)

Terakhir diperbarui: 2026-11-20 · Penanggung jawab: Art · Acuan produk/teknis: `coora-knowledge` (`PRD.md`, `TRD.md`).

> File ini melacak status implementasi backend secara jujur (selesai vs sedang dikerjakan vs belum dimulai) agar aman bila sesi terpotong di tengah jalan.

## Keputusan Arsitektur Aktif (2026-11-20)
- **Bahasa & HTTP Framework**: Go (`gin-gonic/gin`)
- **Database**: Supabase PostgreSQL (**non Data API** — koneksi langsung PostgreSQL via **GORM** `gorm.io/gorm` + `gorm.io/driver/postgres` dengan `PreferSimpleProtocol` + migrasi SQL)
- **Autentikasi**: Custom auth di Go (email + password hash `bcrypt`, access JWT HS256 + refresh token tersimpan hash di DB; **bukan** Supabase Auth)
- **Real-time (TODO / Deferred — Non-Vercel)**: WebSocket hub & LiveKit voice token sudah di-scaffold secara kode, namun **ditandai TODO / bukan prioritas tahap awal** karena memerlukan host non-serverless (tidak bisa berjalan di Vercel serverless functions) dan setup server LiveKit terpisah.
- **Google Workspace Integration**: Adaptasi PoC `backend.bak/poc-google-embed` (OAuth scope `drive.file`, penyimpanan token per-user terenkripsi AES-256-GCM di DB, `files.create` & `permissions.create` + link file Docs/Sheets/Slides dengan `embed_url`, `preview_url`, `web_view_url`).
- **AI (Final Day scope)**: *Belum diimplementasikan* (disisakan untuk Final Day sesuai roadmap).

---

## Sedang Dikerjakan (In Progress)
- Sinkronisasi hasil verifikasi live Supabase PostgreSQL ke `coora-backend` dan `coora-knowledge`.

---

## Sudah Diimplementasi & Terverifikasi (Done)
- [x] `PROGRESS.md`, `ENDPOINT.md`, `.env.example`, `go.mod`, `go.sum`
- [x] Skema SQL migrasi Supabase PostgreSQL (`migrations/000001_init.up.sql`, `000001_init.down.sql`, `migrations/embed.go`) — **terverifikasi diterapkan ke Supabase PostgreSQL live via `DIRECT_URL` (`go run ./cmd/migrate`)**
- [x] Konfigurasi & DB pool (`internal/config`, `internal/db`: dukungan `DATABASE_URL` transaction pooler `?pgbouncer=true` + `DIRECT_URL` untuk migrasi) — **terverifikasi koneksi live Supabase port 6543**
- [x] Modul Auth (`internal/auth`: register, login, refresh token rotation, logout, profile me, JWT middleware) — **terverifikasi unit test + live Supabase PostgreSQL (`TestLiveSupabaseSmoke`)**
- [x] Modul Workspace & Invitations (`internal/workspace`: CRUD workspace, isolasi member `403`, role owner/member, undangan bertoken hash) — **terverifikasi live Supabase PostgreSQL (`TestLiveSupabaseSmoke`)**
- [x] Modul Kanban Tasks (`internal/task`: CRUD task, filter status, move status/position, assignee validation, optimistic concurrency `version` `409`) — **terverifikasi unit test + live Supabase PostgreSQL (`TestLiveSupabaseSmoke`)**
- [x] Modul Google Workspace Links & Embed (`internal/google`: HMAC state, AES-GCM encrypted tokens, `files.create` + `permissions.create`, link file existing dengan `embed_url` `/edit`, `preview_url` `/preview`, `web_view_url`) — **terverifikasi unit test mock + persistensi live Supabase PostgreSQL untuk Docs/Sheets/Slides**
- [x] Modul Chat & Schedule (`internal/chat`, `internal/schedule`: compiled & schema deployed ke Supabase)
- [x] Scaffold Real-time WebSocket Hub & LiveKit Token (`internal/realtime`: unit test lulus, **TODO** integrasi & hosting non-Vercel)
- [x] Pemeriksaan `gofmt`, `go vet ./...`, `go test -count=1 ./...`, `go build ./...`, dan `RUN_LIVE_DB_TEST=1` lulus

---

## TODO / Belum Dimulai / Belum Teruji Live (Pending / Known Gaps)
- **TODO Real-time & Hosting Non-Vercel**: Deploy ke host stateful (VPS/Cloud Run/Railway/Fly.io) + hubungkan LiveKit server nyata untuk mengaktifkan WebSocket & voice room (Vercel tidak mendukung stateful WS/SFU).
- **Google OAuth Live Credentials**: Uji create-file langsung ke Google Drive API dengan `GOOGLE_CLIENT_ID` & `GOOGLE_CLIENT_SECRET` aktif (link/embed URL sudah terverifikasi).
- **Penyelarasan Scope Semifinal Vault (`54cd4ca`, PR #11)**:
  - Tambah modul & migrasi `000002` untuk **Pengingat otomatis & pusat notifikasi** (`notifications`) serta **Check-in progres & hambatan** (`task_checkins`).
  - Putuskan nasib `schedule_availabilities` (voting jadwal ditolak Andika di PR #11).
- **Paket Final (`Final 1`–`Final 3`)**: AI ringkasan rapat, template proyek kuliah, ekspor PDF/CSV sengaja ditahan untuk Final Day.
- Unit/integration test khusus handler Chat & Schedule serta E2E dengan Flutter Web (`coora-frontend`).
