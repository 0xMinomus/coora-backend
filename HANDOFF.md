# HANDOFF.md — Panduan Integrasi Frontend (`coora-frontend` / Flutter Web)

Tanggal: **2026-11-24** · Backend Branch: `main` · Status: **LIVE Stateful Server + Vercel CORS Ready (`https://coora-workspace.vercel.app`)**

Dokumen ini adalah panduan cepat khusus untuk **Anggra (`coora-frontend`)**. Referensi payload lengkap ada di [ENDPOINT.md](ENDPOINT.md) dan spesifikasi mesin di [api/openapi.yaml](api/openapi.yaml).

> **Siap untuk Integrasi Produksi (`coora-workspace.vercel.app`)**:  
> Server VM `https://20-205-4-142.sslip.io` sudah mengizinkan origin `https://coora-workspace.vercel.app` (CORS aktif), redirect OAuth Google sudah diarahkan ke `https://coora-workspace.vercel.app/`, dan mode login username+sandi (`ALLOW_PASSWORD_AUTH=true`) **sementara diaktifkan** untuk user testing. Silakan build & deploy ulang Vercel **tanpa `--dart-define=COORA_DEMO=true`** agar langsung terhubung ke backend live.

---

## 1. Base URL & Kredensial Publik
- **REST API Base URL**: `https://20-205-4-142.sslip.io` *(semua path API dimulai dengan `/api/v1`, kecuali callback OAuth `/auth/google/callback`)*
- **WebSocket Base URL**: `wss://20-205-4-142.sslip.io/api/v1/workspaces/:workspaceId/ws?token=<access_token>`
- **Header wajib endpoint terproteksi**:
  ```http
  Authorization: Bearer <access_token>
  ```
- **Format Timestamp**: Semua waktu dikirim & diharapkan dalam **ISO 8601 UTC** (mis. `2026-11-22T08:15:00Z`). Konversi ke zona waktu lokal pengguna di UI Flutter.
- **CORS & Redirect Aktif**: `https://coora-workspace.vercel.app` (+ `http://localhost:3000`, `http://localhost:5173`, `http://127.0.0.1:3000` untuk lokal), dengan redirect sukses Google Drive/Login ke `https://coora-workspace.vercel.app/`.

---

## 2. Alur Masuk: Testing Sementara (`ALLOW_PASSWORD_AUTH=true`) → Final Google-Only (`F-01`)
- **Mode Testing Aktif Sekarang (`ALLOW_PASSWORD_AUTH=true`, sementara)**: `POST /api/v1/auth/register` dan `POST /api/v1/auth/login` dibuka sementara di VM agar form **username + sandi** (`<username>@coora.invalid`) di `coora-frontend` saat ini dapat langsung dipakai user testing.
- **Target Produksi Final (`ALLOW_PASSWORD_AUTH=false`)**: Setelah fase testing selesai, server akan dikembalikan ke **Google-only** (`ALLOW_PASSWORD_AUTH=false`, di mana `/auth/register` dan `/auth/login` membalas `403 auth_method_disabled`) untuk memakai alur Google Sign-In di bawah:

Pilih salah satu dari 2 cara login di Flutter Web:
1. **OAuth Redirect Browser (Paling mudah di Flutter Web, tanpa perlu setup GIS plugin):**
   - Arahkan browser ke:
     `GET https://20-205-4-142.sslip.io/api/v1/auth/google/start?redirect_to=<URL_CALLBACK_FRONTEND>`
     *(contoh local: `http://localhost:3000/auth/callback` — origin harus termasuk `CORS_ALLOWED_ORIGINS`)*.
   - Setelah user login di Google, backend mengalihkan browser ke `<redirect_to>?code=<ONE_TIME_CODE>`.
   - Halaman callback Flutter membaca query `code`, lalu memanggil:
     `POST /api/v1/auth/google/exchange` dengan body `{"code": "<ONE_TIME_CODE>"}`.
   - Backend membalas `{access_token, refresh_token, token_type, expires_at, user}` (`code` hanya berlaku 1x, TTL 5 menit).
2. **Langsung dengan Google ID Token (bila memakai Google Identity Services / `google_sign_in`):**
   - Kirim `POST /api/v1/auth/google` dengan body `{"id_token": "<GOOGLE_ID_TOKEN>"}` (Client ID Google yang dipakai harus sama dengan `GOOGLE_CLIENT_ID` backend).

### Refresh Token & Logout
- Access token berlaku 60 menit; perbarui dengan `POST /api/v1/auth/refresh` (`{"refresh_token"}`). Refresh token bersifat **single-use rotation** (simpan token baru setiap kali refresh sukses).
- Saat logout, panggil `POST /api/v1/auth/logout` (`{"refresh_token"}`) lalu hapus sesi lokal.

---

## 3. Peta Layar `F-01` s/d `F-22` ke Endpoint Backend

| Layar UI | Fitur / Kebutuhan | Endpoint & Keterangan |
| --- | --- | --- |
| **F-01** Masuk | Tombol *Lanjutkan dengan Google* | `GET /api/v1/auth/google/start?redirect_to=...` → `POST /api/v1/auth/google/exchange` (atau `POST /api/v1/auth/google`) |
| **F-02** Beranda Baru Daftar | Checklist 4 langkah & input link undangan | `GET /api/v1/home` (baca objek `onboarding`: `has_workspace`, `has_invited_member`, `google_connected`, `has_task`) |
| **F-03** Beranda Berjalan | Tugasmu lintas workspace, kartu workspace + %, Jadwal & Voice aktif, Butuh perhatian | `GET /api/v1/home` (`workspaces`, `my_tasks` lengkap dengan `urgency`, `upcoming_schedules`, `active_voice_sessions`, `needs_attention`, `unread_notifications`) |
| **F-04** Buat Workspace | Modal buat kelompok | `POST /api/v1/workspaces` (`{"name","description"}`) |
| **F-05** Undang Anggota | Buat link undangan | `POST /api/v1/workspaces/:workspaceId/invitations` (Owner) → gabungkan returned `token` ke link frontend |
| **F-06** Hubungkan Google Drive | Cek & koneksi izin `drive.file` *(opsional saat onboarding)* | Cek `GET /api/v1/google/oauth/status`, bila belum hubung buka `GET /api/v1/google/oauth/url` di tab/window baru (jgn di iframe!) |
| **F-07** Buat Tugas Pertama | Tambah tugas awal | `POST /api/v1/workspaces/:workspaceId/tasks` |
| **F-08** / **F-09** Halaman Undangan | Pratinjau nama workspace, pengundang, jumlah anggota & status berlaku **sebelum login** | `GET /api/v1/invitations/preview?token=<TOKEN>` (`status`: `valid`, `expired`, `revoked`, `accepted`, atau `404` bila token tidak dikenal) |
| **F-10** / **F-11** Masuk dari Undangan | Gabung setelah login | Simpan token undangan di storage sebelum redirect Google Login; setelah login sukses panggil `POST /api/v1/invitations/accept` (`{"token"}`) |
| **F-12** Ringkasan Workspace | Header/detail workspace & status file Google | `GET /api/v1/workspaces/:id`, `/members`, `/tasks`, `/schedules`, `/google/files`, `/voice/active` |
| **F-13** Papan Tugas (Kanban) | Filter status / milikku, drag-drop, cegah overwrite | `GET /workspaces/:id/tasks?status=...&assignee_id=me`, `PATCH /workspaces/:id/tasks/:taskId` (**selalu kirim `version`!** Bila dapat `409 version_conflict`, refresh board & tampilkan pesan) |
| **F-14** / **F-14b** Detail Tugas & Check-in | Riwayat progres, lapor hambatan, tindak lanjut koordinator | `GET`/`POST /workspaces/:id/tasks/:taskId/checkins`, `GET /workspaces/:id/checkins/blockers`, `PATCH /workspaces/:id/checkins/:checkinId` (Owner) |
| **F-15** Chat Kelompok | Riwayat pesan, edit/hapus pesan sendiri, real-time | `GET`/`POST /workspaces/:id/messages`, `PATCH`/`DELETE /workspaces/:id/messages/:messageId` + WS events `chat.message_*` |
| **F-16** Voice Room | Live audio + online presence | `GET .../voice/active`, `POST .../voice/token` → konek pakai `livekit_client` dengan `livekit_url` & `token`; saat keluar **wajib** panggil `POST .../voice/leave` |
| **F-17** / **F-18** Kalender Kelompok | Jadwal rapat + deadline + slot availability (`FR-19`) | `GET`/`POST`/`PATCH`/`DELETE /workspaces/:id/schedules`, plus `GET`/`POST`/`DELETE /workspaces/:id/availabilities` |
| **F-19** Pusat Notifikasi | Badge unread & daftar notifikasi lintas workspace | `GET /api/v1/notifications`, `PATCH /notifications/:id/read`, `POST /notifications/read-all` *(dan tombol/opsional `POST /workspaces/:id/notifications/sync-deadlines`)* |
| **F-20** File Kelompok & Editor | Buat / tautkan Google Docs, Sheets, Slides | `GET`/`POST /workspaces/:id/google/files`, `POST .../google/files/link`, `DELETE .../google/files/:linkId` |
| **F-21** Pengaturan Workspace | Ubah workspace, role anggota, kelola undangan | `PATCH`/`DELETE /workspaces/:id`, `PATCH`/`DELETE /workspaces/:id/members/:userId`, `GET`/`DELETE /workspaces/:id/invitations/:invId` |
| **F-22** Menu Profil & Putus Drive | Edit profil, status Drive, logout | `GET`/`PATCH /api/v1/auth/me`, `GET`/`DELETE /api/v1/google/oauth`, `POST /api/v1/auth/logout` |

---

## 4. Aturan Teknis Penting Saat Integrasi
1. **Google Docs/Sheets/Slides Embed (`F-20`) — Update Header Vercel & Penanganan Iframe (2026-11-24)**:
   - **Wajib ubah `web/vercel.json` di `coora-frontend`**: Jangan memasang `Cross-Origin-Embedder-Policy: credentialless` (saat ini baris 31) dan `Cross-Origin-Opener-Policy: same-origin` (baris 30).
     - Di **Firefox**, `COEP: credentialless` langsung memblokir `<iframe>` Google Docs dengan `NS_ERROR_DOM_COEP_FAILED`.
     - Di **Chromium**, `COEP: credentialless` memaksa `<iframe>` memuat tanpa cookie sesi Google, sehingga file yang butuh sesi login (mis. hasil `POST /google/files/link` dengan `shared_anyone: false` atau redirect akun Google) dialihkan ke `accounts.google.com` (`X-Frame-Options: DENY`) dan tampil **"refused to connect"** di dalam iframe.
     - **Fix**: Hapus header `Cross-Origin-Embedder-Policy` (atau set ke `unsafe-none`) dan hapus/ubah `Cross-Origin-Opener-Policy` (mis. hapus keduanya atau `same-origin-allow-popups`), lalu redeploy Vercel. Tanpa COOP/COEP (`crossOriginIsolated=false`), build `flutter build web --wasm` (`skwasm`) tetap berjalan normal via fallback single-threaded Wasm.
   - Render `embed_url` (`/edit`) di `iframe` Flutter Web (`HtmlElementView`, tanpa `sandbox` yang membuang `allow-same-origin`).
   - Karena browser non-Chrome/mode Incognito (serta tautan eksternal dengan `shared_anyone: false`) dapat memblokir cookie Google di `iframe`, **selalu tampilkan** tombol fallback *"Buka di Google"* memakai `web_view_url` serta opsi pratinjau read-only `preview_url` (`/preview`). Bila `POST /workspaces/:id/google/files` mengembalikan `share_error` tidak kosong, tampilkan info agar user memastikan izin Drive/buka di tab baru.
   - Jika `POST /workspaces/:id/google/files` membalas `409 google_not_connected`, arahkan user menjalankan alur `F-06` (`GET /api/v1/google/oauth/url`) di tab baru.
2. **WebSocket Keepalive & Reconnect**:
   - Kirim teks `"ping"` tiap ~25–30 detik (server membalas `{"type":"pong"}`).
   - Ketika koneksi WS sempat putus lalu tersambung lagi, **selalu re-fetch** REST endpoint aktif (`tasks`, `messages`, `schedules`, `home`) karena event yang lewat saat offline tidak di-replay oleh hub.
3. **Konflik Optimistik Kanban (`409 version_conflict`)**:
   - Setiap `PATCH /tasks/:taskId` sebaiknya menyertakan `version` terakhir yang tampil di UI. Bila dua anggota memindahkan kartu bersamaan, anggota kedua menerima `409`; UI harus me-refresh daftar tugas dan memberi tahu user agar tidak menimpa diam-diam.
4. **Scope yang Sengaja Belum Ada**:
   - Fitur AI Final Day (`F-30`–`F-32`) serta usulan pasca-semifinal kamera/screen share (`FR-20`, `FR-21`) belum diimplementasikan sesuai batas scope Semifinal.
