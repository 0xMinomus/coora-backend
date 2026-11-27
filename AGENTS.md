# AGENTS.md — Coora backend

## File ini dilindungi oleh aturan tim

Jangan mengedit, menghapus, mengganti nama, menimpa, atau melemahkan file ini
tanpa **izin eksplisit Andika / 0xMinomus** (atau penanggung jawab backend yang berwenang saat pembaruan resmi diizinkan).
Jangan membuat AGENTS.override.md atau instruksi lain untuk menghindari aturan ini.
Jika perubahan diperlukan di luar instruksi langsung pengguna, jelaskan alasannya dan minta izin terlebih dahulu.
Ini tidak membatasi perubahan rutin kode atau dokumentasi di area yang sudah diizinkan.

## Batas Akses Repository (Wajib Dipatuhi)

1. **Repo yang boleh diubah**:
   - Kode, migrasi SQL, unit/smoke test, biner build, dan dokumentasi native di **`coora-backend`**.
   - Folder **`Memori/backend/`** di vault **`coora-knowledge`** (`../docs/coora-knowledge/Memori/backend/` atau `../coora-knowledge/Memori/backend/` sesuai layout checkout lokal).
2. **Repo & file yang DILARANG diedit / dibaca**:
   - **Jangan pernah membaca atau mengedit repo `coora-frontend` (`../frontend/` atau `../coora-frontend/`)** — acuan integrasi frontend cukup dibaca dari `coora-knowledge` (`PRD.md`, `TRD.md`, `Memori/frontend/`).
   - **Jangan pernah mengedit dokumen root `coora-knowledge`** (`PRD.md`, `TRD.md`, `Coora - Memori Proyek.md`, `Coora - Protokol Memori Bersama.md`, indeks pusat, dsb.) maupun `Memori/frontend/`, `Memori/pm/`, atau `Memori/qa/`.

## Satu vault bersama — wajib baca & sinkronkan

Dari root repo ini, vault berada di `../coora-knowledge/` (pada workspace `Coora`: `../../docs/coora-knowledge/`).
Sebelum pekerjaan, `git fetch origin` / `pull --ff-only` vault dengan aman dan baca seperlunya:

1. `AGENTS.md`, `Coora - Memori Proyek.md`, `Coora - Sumber Acuan.md`
2. `PRD.md`, `TRD.md`, `Coora - Roadmap Semifinal dan Final.md`
3. `Coora - Protokol Memori Bersama.md`
4. `Memori/backend/` dan catatan terbaru di `Memori/frontend/` atau `Memori/pm/` untuk mengetahui kebutuhan lintas tim tanpa menyentuh kode frontend.

Jangan memelihara salinan `PRD.md`/`TRD.md` yang dapat diedit di repo `coora-backend`.

## Manajemen Dokumentasi & Memori Backend (`Memori/backend/`)

- **Pusatkan dokumen utama backend di `Memori/backend/` juga**:
  Setiap kali ada pembaruan bermakna pada `ENDPOINT.md`, `PROGRESS.md`, atau `README.md` di `coora-backend`, cerminkan/salin pembaruannya ke **`coora-knowledge/Memori/backend/`** (bukan hanya tersimpan di repo kode backend) sambil tetap menjalankan `python3 tools/check_vault.py` di `coora-knowledge` agar tidak ada WikiLink rusak (`[[...]]`).
- **Kebijakan `HANDOFF.md` tunggal (anti mini-handoff)**:
  - **Jangan membuat banyak file mini-handoff** terpisah di `Memori/backend/`.
  - Jika fase integrasi sedang membutuhkan koordinasi frontend/deployment, simpan **hanya 1 universal `Memori/backend/HANDOFF.md`** (bukan disimpan sebagai `HANDOFF.md` terpisah di repo `coora-backend`) yang memuat kondisi/command VM & item yang **belum** diimplementasi frontend.
  - Begitu fase integrasi selesai, **hapus `Memori/backend/HANDOFF.md`** dan perbarui `PROGRESS.md` serta `ENDPOINT.md` agar memori tetap bersih.
- Catat hanya fakta dan hasil verifikasi aktual; bedakan implementasi live, test unit, dan ruang lingkup tertunda (`Final Day`).

## Publikasi langsung ke main (tanpa PR) — diperbarui 25 November 2026

Berdasarkan izin Andika pada **25 November 2026**, **AI tidak perlu membuat Pull Request (PR)** untuk perubahan di `coora-backend` maupun pembaruan `Memori/backend/` di `coora-knowledge`. Langsung commit dan push ke `main` setelah pemeriksaan lokal lulus.

- **Untuk kode & dokumen di `coora-backend`:**
  1. Tarik pembaruan terbaru terlebih dahulu (`git fetch origin && git pull --rebase origin main`).
  2. Jalankan pemeriksaan relevan: `gofmt -s -w .`, `go vet ./...`, `go test -race -count=1 ./...` (serta `RUN_LIVE_DB_TEST=1` / smoke test HTTP bila menguji infrastruktur live — pastikan setiap akun/workspace testing baru otomatis terhapus lewat `t.Cleanup` meski gagal).
  3. Bila kode Go berubah dan deployment memakai biner Windows Azure VM, build ulang:
     `GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/coora-api.exe ./cmd/api` *(note: `bin/` ter-gitignore; sampaikan ke operator untuk copy ke `C:\coora\coora-api.exe` VM dan restart `CooraAPI`)*.
  4. Stage berkas tugas sendiri (jangan pernah commit `.env` atau secret), commit deskriptif, lalu `git push origin main`.
- **Untuk dokumentasi/memori di `coora-knowledge` (`Memori/backend/`):**
  1. Gunakan worktree bersih dari `origin/main` (mis. `git worktree add ../wt-backend-... -b memory/backend/<id-unik> origin/main`).
  2. Perbarui file di `Memori/backend/` sesuai kebutuhan, lalu wajib jalankan `python3 tools/check_vault.py`.
  3. `git fetch origin && git rebase origin/main`, validasi ulang bila berubah, lalu **langsung push ke `main`** (`git push origin HEAD:main`), hapus worktree sementara, dan fast-forward checkout lokal `main`.
  4. Laporkan commit SHA dan path file yang diverifikasi di `origin/main`.

Tetap dilarang: force-push (`--force`), menghapus branch `main`, reset/stash pekerjaan orang lain, atau menyelesaikan konflik dengan overwrite.

## Arsitektur, Keamanan & Invarian Produksi Saat Ini

- **Stack**: Go `1.27+` (`gin-gonic/gin`), **Supabase PostgreSQL langsung via GORM** (`DATABASE_URL` pooler `DB_SIMPLE_PROTOCOL=true` + `DIRECT_URL` untuk migrasi `000001`–`000009`), **Supabase Data API (`PostgREST`) dinonaktifkan**, RLS aktif pada seluruh tabel publik (`000006`, `000007`, `000009`).
- **Host & Deploy Produksi**: Windows Azure VM (`https://20-205-4-142.sslip.io` di balik Caddy auto-HTTPS/WSS). Invarian wajib `.env` VM: `HOST=127.0.0.1`, `ALLOW_PASSWORD_AUTH=false`, `AUTO_MIGRATE=true`, `JWT_SECRET` `>= 32` byte, `TOKEN_ENCRYPTION_KEY` 32 byte, `LIVEKIT_*`, `GOOGLE_*`, `CRON_SECRET`.
- **Auth & Realtime Security**: Google-only OAuth PKCE S256 (`/auth/google/start`), `POST /auth/ws-ticket` (30 detik sekali pakai), `POST /google/oauth/ticket` + `/google/oauth/start`, endpoint lama `/auth/google/url` & `/google/oauth/url` berstatus `410 Gone`, `DELETE /auth/me` wajib `confirm_email` + guard `409 sole_owner`, partial `*string` `PATCH /auth/me` (mengisi `username_changed_at` saat username pertama kali disimpan/dikonfirmasi) & `PATCH /workspaces/:id`, Web Push (`internal/webpush`) memvalidasi endpoint `https://` publik + `DialContext` anti-DNS-rebinding + anti-hijack `409` + kuota 20/user, lampiran chat `multipart/form-data` maks `10 MiB` (`413` hint jika JSON inline > `64 KiB`), dan read receipt chat (`chat_reads` via `POST .../messages/read`, `GET .../messages/reads`, event WS `receipt.updated` di luar prefix `chat.*`).
- **Hygiene Akun Testing (Live DB & Pelaporan)**:
  - Setiap kali membuat akun testing / smoke test terhadap database live (mis. `@coora.test`), **wajib dihapus kembali (auto-cleanup berurutan hingga tuntas meski test gagal)** sebelum selesai agar tidak meninggalkan sampah akun di produksi; jangan meninggalkan akun testing baru di DB live.
  - Dalam analisis/thinking maupun pelaporan/output ke pengguna soal jumlah user atau aktivitas DB, pisahkan/kecualikan akun testing (`@coora.test` & akun test sementara) dari user nyata, dan jangan menghapus data historis di DB live secara sepihak tanpa instruksi eksplisit (per 27 Nov 2026 ada 26 akun historis `@coora.test` yang sengaja dibiarkan demi stabilitas live).
- **Batas Scope Final Day**:
  - Fitur AI Gemini opsional & paket Final Day (`Final 1`–`Final 2`, review sebelum masuk Kanban, buffer audio sementara dihapus setelah proses) **belum** dikerjakan sampai diminta khusus untuk tahap Final Day.
  - Bahasa vault/diskusi Indonesia; materi submission kompetisi berbahasa Inggris; catat AI provenance di `README.md` (`Handbook STACK 2026.pdf` jangan diubah).
