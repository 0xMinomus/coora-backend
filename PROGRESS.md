# Backend Progress — Coora (`coora-backend`)

Terakhir diperbarui: 2026-11-26 · Penanggung jawab: Art · Acuan produk/teknis: `0xMinomus/coora-knowledge` (`PRD.md`, `TRD.md`).

> File ini melacak status implementasi backend secara akurat (`selesai` vs `validasi live` vs `tahap lanjutan`).

## Keputusan Arsitektur Aktif (2026-11-26)
- **Bahasa & HTTP Framework**: Go (`gin-gonic/gin`)
- **Database**: Supabase PostgreSQL (**non Data API** — koneksi langsung PostgreSQL via **GORM** `gorm.io/gorm` + `gorm.io/driver/postgres` dengan `PreferSimpleProtocol` + migrasi SQL `000001`–`000007`)
- **Autentikasi & Keamanan**: **Google Sign-In only** (`ALLOW_PASSWORD_AUTH=false` menonaktifkan `/auth/register` & `/auth/login` dengan `403 auth_method_disabled`), `/auth/google/start` terikat cookie + **PKCE S256**, single-use nonce `oauth_used_nonces`, Google Drive OAuth via `POST /google/oauth/ticket` + `/google/oauth/start?ticket=...`, `POST /auth/ws-ticket` (30 detik sekali pakai), JWT HS256 (wajib `>= 32` byte), refresh token atomik `FOR UPDATE` + reuse family revocation (`30d`), `auth.ActiveAuth` revokasi instan, dan RLS aktif pada seluruh tabel publik (`000006`).
- **Real-time & Voice**: WebSocket hub (`ws.connected`, `presence.updated`, broadcast per workspace termasuk `notification.created`, race-free `sendMu`, limit payload `4096` byte, evict otomatis saat kick/hapus) & LiveKit voice (`voice/token`, `voice/leave`, `voice/end` owner-only, `RemoveParticipant`/`DeleteRoom` Twirp).
- **Chat Media & Web Push**: Blob voice note (`5 MiB`, maks `100` file / `50 MiB` per workspace) + lampiran chat `image`, `document`, `audio` (`10 MiB`, maks `200` file / `100 MiB` per workspace, magic bytes tervalidasi); notifikasi taskbar OS via pure Go RFC 8291/8292 Web Push (`internal/webpush` + keypair VAPID otomatis di `app_settings`).
- **Google Workspace Integration**: OAuth scope `openid email drive.file` terenkripsi AES-256-GCM, pembuatan/penautan **Docs, Sheets, Slides, Forms, & Notes** (`embed_url`, `preview_url`, `web_view_url`), dengan izin `type: "anyone"` agar iframe 1-tab tetap berjalan lintas sesi.
- **AI (Final Day scope)**: *Belum diimplementasikan* (ditunda ke fase Final Day).

---

## Sudah Diimplementasi & Terverifikasi Unit Test (`main` @ `455f7d6`+)
- [x] `ENDPOINT.md` (v0.4), `api/openapi.yaml`, `README.md`, `Makefile`, `Dockerfile` (non-root `USER coora`), `.github/workflows/ci.yml` *(dan universal `HANDOFF.md` + salinan dokumen dipusatkan di `0xMinomus/coora-knowledge` `Memori/backend/`)*
- [x] **Deploy Live Stateful di Windows Azure VM (`https://20-205-4-142.sslip.io`)**: `coora-api.exe` + Caddy auto-HTTPS; biner Windows `bin/coora-api.exe` siap diperbarui untuk setiap rilis `main` (`AUTO_MIGRATE=true` otomatis menjalankan migrasi `000005`–`000007` via `DIRECT_URL`).
- [x] Skema SQL migrasi Supabase PostgreSQL (`000001_init` s/d `000007_security_fixes_attachments_google_push`).
- [x] Modul Auth (`internal/auth`): Google-only Sign-In, PKCE S256, `POST /auth/ws-ticket`, partial `*string` `PATCH /auth/me` (memperbaiki bug reset PP/display_name), `DELETE /auth/me` wajib `confirm_email` + `409 sole_owner` guard, replay-safe refresh rotation.
- [x] Modul Workspace & Invitations (`internal/workspace`): isolasi member, partial `*string` `PATCH /workspaces/:id` + `my_role`, `FOR UPDATE` `409 last_owner` guard, auto-cleanup task assignee & availability saat keluar, owner-only `GET /invitations`, open invite dipaksa `member`.
- [x] Modul Kanban Tasks & Check-ins (`internal/task`, `internal/checkin`): filter assignee SQL, `version` `409 version_conflict`, blocker status `open|acknowledged|resolved|none`, reset `coordinator_note`/`resolved_at`, notifikasi hanya saat perubahan relevan.
- [x] Modul Chat, Voice Notes, & Attachments (`internal/chat`): pesan teks, reply cross-tenant guard, voice notes (`000005`), foto/dokumen/audio attachments (`000007`), magic-bytes verification, workspace quota, streaming byte-range `206` via `Bearer`/`?ticket=`/`?token=`, & cascade cleanup saat hapus pesan.
- [x] Modul Schedule & Availability (`internal/schedule`): CRUD jadwal (termasuk field `color`), availability slot, reminder cross-tenant guard.
- [x] Modul Notifications & Web Push Taskbar (`internal/notification`, `internal/webpush`): pusat notifikasi, sync deadline, cron `X-Cron-Secret`, WebSocket `notification.created`, serta endpoint `/notifications/push/*` (VAPID auto-init/DB persistence + RFC 8291/8292 delivery).
- [x] Modul Google Workspace OAuth & Embed (`internal/google`): ticket OAuth `POST /google/oauth/ticket` + `/google/oauth/start`, cek `ErrGoogleEmailMismatch`, Docs/Sheets/Slides/Forms/Notes (`create` & `link`).
- [x] Modul Realtime Hub & Beranda (`internal/realtime`, `internal/home`): WS hub + presence + LiveKit Twirp kick/end + `GET /api/v1/home` teroptimasi CTE.
- [x] Verifikasi kode: `gofmt -s -w .`, `go vet ./...`, `go test -race -count=1 ./...` lulus di seluruh 12 package uji, serta build `bin/coora-api.exe`.

---

## Tindakan Deploy & Tahap Lanjutan (Pending Live / Roadmap)
- **Deploy VM Azure & Validasi Produksi**:
  - Salin `bin/coora-api.exe` terbaru ke Azure VM, pastikan `.env` produksi menyetel `ALLOW_PASSWORD_AUTH=false`, `HOST=127.0.0.1`, `AUTO_MIGRATE=true`, `JWT_SECRET` (`>= 32` byte), `TOKEN_ENCRYPTION_KEY`, dan restart task `CooraAPI`.
  - Matikan Supabase Data API / hapus `public` dari Exposed Schemas di Supabase Dashboard sesuai checklist keamanan infrastruktur.
- **Integrasi `coora-frontend` v0.4**:
  - Migrasi pemanggil dari `/google/oauth/url` (`410`) ke `POST /google/oauth/ticket` + `/google/oauth/start?ticket=...`, PKCE pada `/auth/google/start`, `POST /auth/ws-ticket`, `confirm_email` pada `DELETE /auth/me`, UI attachment chat, Google Forms/Notes, `Schedule.color`, dan Service Worker Web Push.
- **Paket Final (`Final 1`–`Final 2` / AI)**: ringkasan rapat Gemini + template proyek dikerjakan pada fase lanjutan sesuai arahan tim.
