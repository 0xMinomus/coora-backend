# Backend Progress — Coora (`coora-backend`)

Terakhir diperbarui: 2026-11-20 · Penanggung jawab: Art · Acuan produk/teknis: `coora-knowledge` (`PRD.md`, `TRD.md`).

> File ini melacak status implementasi backend secara jujur (selesai vs sedang dikerjakan vs belum dimulai) agar aman bila sesi terpotong di tengah jalan.

## Keputusan Arsitektur Aktif (2026-11-20)
- **Bahasa & HTTP Framework**: Go (`gin-gonic/gin`)
- **Database**: Supabase PostgreSQL (**non Data API** — koneksi langsung PostgreSQL via `pgx/v5` pool + migrasi SQL)
- **Autentikasi**: Custom auth di Go (email + password hash `bcrypt`, access JWT HS256 + refresh token tersimpan hash di DB; **bukan** Supabase Auth)
- **Real-time**: LiveKit (voice rooms via server-signed LiveKit JWT) + WebSocket (event board/chat/schedule per workspace)
- **Google Workspace Integration**: Adaptasi PoC `backend.bak/poc-google-embed` (OAuth scope `drive.file`, penyimpanan token per-user terenkripsi AES-256-GCM di DB, `files.create` & `permissions.create` + link file Docs/Sheets/Slides)
- **AI (Final Day scope)**: *Belum diimplementasikan* (disisakan untuk kandidat `FD-01` / `FD-03` sesuai roadmap)

---

## Sedang Dikerjakan (In Progress)
- Sinkronisasi catatan sesi ke `coora-knowledge/Memori/backend/` sesuai protokol memori.

---

## Sudah Diimplementasi & Terverifikasi Kompilasi / Unit Test (Done)
- [x] `PROGRESS.md`, `ENDPOINT.md`, `.env.example`, `go.mod`, `go.sum`
- [x] Skema SQL migrasi Supabase PostgreSQL (`migrations/000001_init.up.sql`, `000001_init.down.sql`, `migrations/embed.go`)
- [x] Konfigurasi, DB pool (`pgxpool` + simple protocol option), migration runner, CORS & Request-ID/Error envelope (`internal/config`, `internal/db`, `internal/httputil`)
- [x] Modul Auth (`internal/auth`: register, login, refresh token rotation, logout, profile me, JWT middleware) + unit test `TestAuthLifecycleAndHandlers` lulus
- [x] Modul Workspace & Invitations (`internal/workspace`: CRUD workspace, anggota, role owner/member, undangan bertoken hash, membership middleware)
- [x] Modul Kanban Tasks (`internal/task`: CRUD task, filter status, move status/position, optimistic concurrency `version`, broadcast WS) + unit test `TestKanbanTaskCRUDAndOptimisticLock` lulus
- [x] Modul Chat (`internal/chat`: list pagination, kirim, edit, hapus pesan + broadcast WS)
- [x] Modul Schedule, Availability & Reminders (`internal/schedule`: jadwal bersama, slot ketersediaan rapat FR-19, reminder)
- [x] Modul Real-time WebSocket Hub & LiveKit Token (`internal/realtime`: workspace-scoped WS hub + LiveKit JWT signer + voice session tracking) + unit test `TestLiveKitMintRoomToken` & `TestHubBroadcastIsolation` lulus
- [x] Modul Google Workspace OAuth & File Links (`internal/google`: HMAC state, AES-GCM encrypted tokens, `files.create` + `permissions.create`, link file existing) + unit test `TestParseGoogleFileRef` & `TestEncryptDecryptAndOAuthCreateFileFlow` lulus
- [x] Server & Migrator Entrypoints (`internal/server/router.go`, `cmd/api/main.go`, `cmd/migrate/main.go`)
- [x] Pemeriksaan `gofmt`, `go vet ./...`, `go test -v ./...`, `go build ./...` lulus lokal

---

## Belum Dimulai / Belum Teruji Live (Pending / Known Gaps)
- Penyelarasan terhadap keputusan scope terbaru vault (`54cd4ca`, PR #11, 20 Nov 2026):
  - Perlu menambah modul/tabel Semifinal: **Pengingat otomatis & pusat notifikasi** (`notifications` read/unread, idempoten, berhenti saat task `completed`) serta **Check-in progres dan hambatan** per tugas (`task_checkins` / blocker resolution).
  - Catatan: endpoint `availabilities` sempat di-scaffold awal sebelum membaca PR #11 (Andika menolak voting jadwal); pertahankan atau nonaktifkan nanti sesuai konfirmasi tim.
  - Paket Final yang disepakati (`Final 1` AI audio+review lengkap, `Final 2` template proyek kuliah, `Final 3` ekspor laporan PDF/CSV) sengaja **belum** diimplementasikan.
- Uji integrasi langsung terhadap instance Supabase PostgreSQL nyata (`DATABASE_URL` belum dikonfigurasi di environment ini).
- Unit/integration test khusus repository PostgreSQL untuk `internal/workspace`, `internal/chat`, dan `internal/schedule` (saat ini terverifikasi kompilasi + `go vet`, belum dijalankan terhadap DB live).
- Uji koneksi LiveKit server nyata & Google OAuth live credentials (`LIVEKIT_*`, `GOOGLE_CLIENT_*` belum dikonfigurasi).
- Uji end-to-end dengan Flutter Web (`coora-frontend`).
- Integrasi AI Gemini & `task_suggestions` (ditahan sesuai roadmap untuk Final Day `FD-01`/`FD-03`).
- `api/openapi.yaml` (kontrak sementara didokumentasikan di `ENDPOINT.md`).
