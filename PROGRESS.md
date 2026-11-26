# Backend Progress — Coora (`coora-backend`)

Terakhir diperbarui: 2026-11-27 · Penanggung jawab: Art · Acuan produk/teknis: `0xMinomus/coora-knowledge` (`PRD.md`, `TRD.md`).

> Fase Semifinal + Security Remediation & Integrasi v0.4.1 **selesai dan terverifikasi live** per 2026-11-27 (`HANDOFF.md` ditutup/dihapus karena fase integrasi telah rampung).

## Keputusan Arsitektur Aktif (2026-11-27)
- **Bahasa & HTTP Framework**: Go (`gin-gonic/gin`)
- **Database**: Supabase PostgreSQL (**non Data API** — koneksi langsung PostgreSQL via **GORM** `gorm.io/gorm` + `gorm.io/driver/postgres` dengan `PreferSimpleProtocol` + migrasi SQL `000001`–`000009`; Supabase Data API / `PostgREST` dimatikan)
- **Autentikasi & Keamanan**: **Google Sign-In only** (`ALLOW_PASSWORD_AUTH=false`, `HOST=127.0.0.1` di belakang Caddy, `JWT_ACCESS_TTL_MINUTES=15`), `/auth/google/start` terikat cookie + **PKCE S256**, single-use nonce `oauth_used_nonces`, username unik per pengguna (`users.username` + `username_changed_at`, akun baru mulai kosong agar `/complete-profile` terpicu, simpan & kunci `username_changed_at` — termasuk saat pengguna memilih mempertahankan usulan username awal — via `PATCH /auth/me` dengan `409 username_taken` & `/auth/username/check`), Google Drive OAuth via `POST /google/oauth/ticket` + `/google/oauth/start?ticket=...`, `POST /auth/ws-ticket` (30 detik sekali pakai), JWT HS256 (`>= 32` byte), refresh token atomik `FOR UPDATE` + reuse family revocation (`30d`), `auth.ActiveAuth` revokasi instan, dan RLS aktif pada seluruh tabel publik (`000006`, `000007`, `000009`).
- **Real-time & Voice**: WebSocket hub (`ws.connected`, `presence.updated`, `typing.updated` dari `typing.update` + rate-limit, `receipt.updated` di luar prefix `chat.*`, `notification.created`, race-free `sendMu`, limit payload `4096` byte, evict otomatis saat kick/hapus) & LiveKit Cloud voice (`voice/token`, `voice/leave`, `voice/end` owner-only, `RemoveParticipant`/`DeleteRoom` Twirp).
- **Chat Media & Web Push**: Voice note (`5 MiB`, maks `100` file / `50 MiB` per workspace) + lampiran chat `image`, `document`, `audio` (`10 MiB`, maks `200` file / `100 MiB` per workspace, magic bytes tervalidasi, `413` hint jika JSON inline > 64 KiB); Web Push taskbar OS RFC 8291/8292 (`internal/webpush` dengan proteksi anti-SSRF/DNS-rebinding `DialContext`, validasi kunci RFC 8291, anti-hijack ownership `409`, kuota maks `20`/akun, keypair VAPID tersimpan di `app_settings`).
- **Google Workspace Integration**: OAuth scope `openid email drive.file` terenkripsi AES-256-GCM, pembuatan/penautan **Docs, Sheets, Slides, Forms, & Notes** (`embed_url`, `preview_url`, `web_view_url`), dengan izin `type: "anyone"` agar iframe 1-tab tetap berjalan lintas sesi.
- **AI (Final Day scope)**: *Belum diimplementasikan* (disimpan untuk tahap Final Day).

---

## Sudah Diimplementasi & Terverifikasi (Selesai — Fase Semifinal & v0.4.1)
- [x] **Dokumentasi & Kontrak API**: [ENDPOINT.md](ENDPOINT.md) (v0.4.1), [api/openapi.yaml](api/openapi.yaml) (`v0.4.1`, 62 paths), [README.md](README.md) (termasuk `Provenance`), `PROGRESS.md`, `Makefile`, `Dockerfile` (non-root `USER coora`), `.github/workflows/ci.yml` — tersalin rapi ke `0xMinomus/coora-knowledge` `Memori/backend/`.
- [x] **Deploy Live Stateful di Windows Azure VM (`https://20-205-4-142.sslip.io`)**: `CooraAPI` (`bin/coora-api.exe`) + Caddy auto-HTTPS berjalan di balik reverse proxy dengan `.env` produksi terkunci (`ALLOW_PASSWORD_AUTH=false`, `HOST=127.0.0.1`, `AUTO_MIGRATE=true`, `JWT_ACCESS_TTL_MINUTES=15`, `LIVEKIT_API_SECRET` aktif).
- [x] **Migrasi Database Supabase (`000001`–`000009`) & Non-Data-API**: diterapkan ke Supabase PostgreSQL live via `DIRECT_URL` (`AUTO_MIGRATE=true`), Data API dinonaktifkan di Supabase Dashboard, dan RLS aktif pada semua tabel publik.
- [x] **Modul Auth (`internal/auth`)**: Google-only Sign-In (`403 auth_method_disabled` untuk password), PKCE S256, `410 Gone` pada `/auth/google/url`, `POST /auth/ws-ticket`, `username` unik + `username_changed_at` (`PATCH /auth/me` & `GET /auth/username/check`, akun baru kosong + pengisian `username_changed_at` saat konfirmasi awal), partial `*string` `PATCH /auth/me` (memperbaiki bug reset PP/display_name), `DELETE /auth/me` wajib `confirm_email` + `409 sole_owner` guard, replay-safe refresh rotation.
- [x] **Modul Workspace & Invitations (`internal/workspace`)**: isolasi member, `Member.username` pada `/members`, partial `*string` `PATCH /workspaces/:id` + `my_role`, `FOR UPDATE` `409 last_owner` guard, auto-cleanup task assignee, availability, & `chat_reads` saat keluar, owner-only `GET /invitations`, open invite dipaksa `member`.
- [x] **Modul Kanban Tasks & Check-ins (`internal/task`, `internal/checkin`)**: filter assignee SQL, `version` `409 version_conflict`, blocker status `open|acknowledged|resolved|none`, reset `coordinator_note`/`resolved_at`, notifikasi hanya saat perubahan relevan.
- [x] **Modul Chat, Voice Notes, Attachments, & Read Receipts (`internal/chat`)**: pesan teks, `sender_username` pada pesan, reply cross-tenant guard, read receipts (`000009_chat_reads`, `POST .../messages/read` monotonik & WS `receipt.updated`, `GET .../messages/reads`), voice notes (`000005`), foto/dokumen/audio attachments (`000007`), magic-bytes verification, workspace quota, streaming byte-range `206` via `Bearer`/`?ticket=`/`?token=`, `413` hint bila JSON > 64 KiB, & cascade cleanup saat hapus pesan.
- [x] **Modul Schedule & Availability (`internal/schedule`)**: CRUD jadwal (termasuk field `color`), availability slot, reminder cross-tenant guard.
- [x] **Modul Notifications & Web Push Taskbar (`internal/notification`, `internal/webpush`)**: pusat notifikasi (validasi UUID `workspace_id`), sync deadline, cron `X-Cron-Secret`, WebSocket `notification.created`, `/notifications/push/*` dengan hardening anti-SSRF, anti-hijack endpoint conflict `409`, & kuota 20 perangkat/akun.
- [x] **Modul Google Workspace OAuth & Embed (`internal/google`)**: ticket OAuth `POST /google/oauth/ticket` + `/google/oauth/start` (`410` pada `/google/oauth/url`), cek `ErrGoogleEmailMismatch`, Docs/Sheets/Slides/Forms/Notes (`create` & `link`).
- [x] **Modul Realtime Hub & Beranda (`internal/realtime`, `internal/home`)**: WS hub + presence + `typing.update` → `typing.updated` (`typing|recording|idle`) + LiveKit Twirp kick/end + `GET /api/v1/home` teroptimasi CTE.
- [x] **Verifikasi Unit, Race, & Live Smoke Test (2026-11-27)**:
  - `gofmt -s -w .`, `go vet ./...`, dan `go test -race -count=1 ./...` lulus di seluruh 12 package uji (`auth`, `chat`, `checkin`, `google`, `home`, `notification`, `realtime`, `schedule`, `server`, `task`, `webpush`, `workspace`).
  - `RUN_LIVE_DB_TEST=1 go test -timeout 60s -v ./internal/server -run TestLiveSupabaseSmoke` lulus penuh (`7.71s`) terhadap live Supabase PostgreSQL setelah migrasi `000009_chat_reads` (termasuk `POST .../messages/read`, `404` unknown message, & `GET .../messages/reads`).
  - Smoke test HTTP HTTPS ke `https://20-205-4-142.sslip.io` (2026-11-26) terverifikasi: `GET /api/v1/health` `200 db: ok`, `POST /auth/login` & `/auth/register` `403`, `/auth/google/url` `410`, `/auth/google/start` PKCE `302`, `/internal/reminders/process` `200` (dengan `X-Cron-Secret`), serta akses HTTP langsung port `:8080` pada IP VM tidak terbuka.

---

## Ruang Lingkup Tahap Lanjutan (Di Luar Fase Ini / Final Day)
- **Paket Final Day (`Final 1`–`Final 2` / AI)**: ringkasan rapat Gemini + template proyek dikerjakan pada fase Final Day sesuai scope tim.
- **Pemeliharaan Pascafase (Opsional)**:
  - Menghapus fallback legacy query `?token=` pada `handleWS` & `RequireAuthAllowQuery` setelah seluruh client frontend dipastikan memakai `POST /api/v1/auth/ws-ticket` (`?ticket=`).
  - Rotasi berkala secret produksi & verifikasi akses log Caddy memakai redaksi query sensitif bila diaktifkan.
