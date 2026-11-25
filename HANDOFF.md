# HANDOFF.md — Panduan Integrasi Frontend (`coora-frontend` / Flutter Web)

Tanggal: **2026-11-24** · Backend Branch: `main` · Status: **LIVE Stateful Server (`https://www.coora.tech` / `https://coora.tech` + `https://coora-workspace.vercel.app`)**

Dokumen ini adalah panduan cepat khusus untuk **Anggra (`coora-frontend`)**. Referensi payload lengkap ada di [ENDPOINT.md](ENDPOINT.md) dan spesifikasi mesin di [api/openapi.yaml](api/openapi.yaml).

> **Status Produksi Aktif (`https://www.coora.tech`)**:  
> Server VM `https://20-205-4-142.sslip.io` sudah mengizinkan origin `https://coora.tech`, `https://www.coora.tech`, dan `https://coora-workspace.vercel.app`, dengan redirect OAuth Google ke `https://coora.tech/`. Undangan link terbuka (`email == ""`) kini bersifat multi-use selama masa berlaku `expires_at` (tidak mati setelah 1 anggota masuk), dan izin Google Drive file baru memakai `type: "anyone"` agar tetap bisa diedit langsung di dalam `iframe` 1-tab Coora.

---

## 1. Base URL & Kredensial Publik
- **REST API Base URL**: `https://20-205-4-142.sslip.io` *(semua path API dimulai dengan `/api/v1`, kecuali callback OAuth `/auth/google/callback`)*
- **WebSocket Base URL**: `wss://20-205-4-142.sslip.io/api/v1/workspaces/:workspaceId/ws?token=<access_token>`
- **Header wajib endpoint terproteksi**:
  ```http
  Authorization: Bearer <access_token>
  ```
- **Format Timestamp**: Semua waktu dikirim & diharapkan dalam **ISO 8601 UTC** (mis. `2026-11-22T08:15:00Z`). Konversi ke zona waktu lokal pengguna di UI Flutter.
- **CORS & Redirect Aktif**: `https://coora.tech`, `https://www.coora.tech`, `https://coora-workspace.vercel.app` (+ `http://localhost:3000`, `http://localhost:5173`, `http://127.0.0.1:3000` untuk lokal), dengan redirect sukses Google Login ke `https://coora.tech/auth/callback` dan Google Drive connect ke `https://coora.tech/`.

---

## 2. Alur Masuk: Google-Only (`F-01`)
- **Mode Produksi Aktif (`ALLOW_PASSWORD_AUTH=false`)**: Login/registrasi memakai akun Google (`/api/v1/auth/register` dan `/api/v1/auth/login` dinonaktifkan dengan `403 auth_method_disabled`). Gunakan alur Google Sign-In di bawah:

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
| **F-15** Chat Kelompok | Riwayat pesan, voice note, edit/hapus pesan sendiri, real-time | `GET`/`POST /workspaces/:id/messages`, `POST .../voice-notes`, `POST .../messages/voice-note`, `GET .../voice-notes/:voiceNoteId` (`Bearer` atau `?token=`), `PATCH`/`DELETE .../messages/:messageId` + WS `chat.message_*` |
| **F-16** Voice Room | Live audio + online presence | `GET .../voice/active`, `POST .../voice/token` → konek pakai `livekit_client` dengan `livekit_url` & `token`; saat keluar **wajib** panggil `POST .../voice/leave` |
| **F-17** / **F-18** Kalender Kelompok | Jadwal rapat + deadline + slot availability (`FR-19`) | `GET`/`POST`/`PATCH`/`DELETE /workspaces/:id/schedules`, plus `GET`/`POST`/`DELETE /workspaces/:id/availabilities` |
| **F-19** Pusat Notifikasi | Badge unread & daftar notifikasi lintas workspace | `GET /api/v1/notifications`, `PATCH /notifications/:id/read`, `POST /notifications/read-all` *(dan tombol/opsional `POST /workspaces/:id/notifications/sync-deadlines`)* |
| **F-20** File Kelompok & Editor | Buat / tautkan Google Docs, Sheets, Slides | `GET`/`POST /workspaces/:id/google/files`, `POST .../google/files/link`, `DELETE .../google/files/:linkId` |
| **F-21** Pengaturan Workspace | Ubah workspace, role anggota, kelola undangan | `PATCH`/`DELETE /workspaces/:id`, `PATCH`/`DELETE /workspaces/:id/members/:userId`, `GET`/`DELETE /workspaces/:id/invitations/:invId` |
| **F-22** / **F-23** Menu Profil, Putus Drive & Hapus Akun | Edit profil, status Drive, logout, hapus akun (`F-23b`) | `GET`/`PATCH`/`DELETE /api/v1/auth/me` *(DELETE mengembalikan `409 sole_owner` bila masih menjadi satu-satunya koordinator di workspace beranggota >1)*, `GET`/`DELETE /api/v1/google/oauth`, `POST /api/v1/auth/logout` |

---

## 4. Aturan Teknis Penting Saat Integrasi
1. **Google Docs/Sheets/Slides Embed (`F-20`) — Keep-Alive DOM Iframe 1-Tab (Update 2026-11-24)**:
   - **Header Vercel (`web/vercel.json`)**: Penghapusan `Cross-Origin-Embedder-Policy: credentialless` dan `Cross-Origin-Opener-Policy: same-origin` sudah terverifikasi live di `https://www.coora.tech/`. Pastikan keduanya tetap **tidak** dipasang lagi agar `iframe` Google Docs tidak terblokir di Firefox (`NS_ERROR_DOM_COEP_FAILED`) maupun Chromium (`refused to connect`). *(Build `--wasm` / `skwasm` tetap aman via fallback single-threaded Wasm.)*
   - **Bug yang wajib diperbaiki di FE (`lib/features/files/files_page.dart` & `lib/app/router.dart`) — Jangan Destroy/Recreate `<iframe>` saat pindah file atau pindah tab workspace**:
     - Saat ini `files_page.dart` hanya me-render 1 `_Embed(key: ValueKey('${f.id}-$_preview'))` aktif, sehingga tiap kali user pindah dari File A → File B → File A (atau pindah ke `/w/:id/chat` lalu balik ke `/w/:id/file` di `ShellRoute`), Flutter menghancurkan elemen `<iframe>` lama dan membuat `<iframe>` baru dari nol.
     - Akibatnya, sesi Google Docs lama belum langsung timeout di server Google dan `<iframe>` baru memunculkan **pengunjung "Anonim" tambahan tiap kali ganti file/tab** (makin sering pindah, makin banyak Anonim menumpuk), sekaligus menghapus state/sesi `Sign in` di iframe tersebut.
     - **Fix yang diharapkan (sesuai filosofi Coora 1 aplikasi / 1 tab tanpa buka tab baru, dan temuan `FINDINGS.md` §5)**:
       1. Di `files_page.dart`: simpan daftar file yang sudah dibuka pada sesi workspace lalu render memakai **`IndexedStack` / `Stack` + `Offstage`** (key per `fileId + previewMode`) agar DOM `<iframe>` file yang sudah dibuka tetap hidup di background, tidak reload ulang, dan tidak memicu Anonim baru.
       2. Di `router.dart` / `WorkspaceFrame`: jika memungkinkan, pertahankan state/DOM `FilesPage` (atau `StatefulShellRoute` / `Offstage` untuk route `file` dalam workspace aktif) saat user bolak-balik antara Chat/Tugas/Kalender/File sehingga `<iframe>` dokumen tidak hancur setiap pindah menu workspace.
   - **Mode Default & OAuth**:
     - Tetap render `embed_url` (`/edit`) secara default di `iframe` Flutter Web (`HtmlElementView`, tanpa `sandbox` yang membuang `allow-same-origin`) agar kolaborasi edit berjalan penuh di dalam 1 tab Coora (backend menjaga izin Drive `type: "anyone"` untuk kebutuhan embed ini). Tetap sediakan toggle `preview_url` (`Baca saja`) dan tombol fallback `web_view_url` (`Buka di Google`).
     - Jika `POST /workspaces/:id/google/files` membalas `409 google_not_connected`, arahkan user menjalankan alur `F-06` (`GET /api/v1/google/oauth/url`) di tab baru.
2. **WebSocket Keepalive & Reconnect**:
   - Kirim teks `"ping"` tiap ~25–30 detik (server membalas `{"type":"pong"}`).
   - Ketika koneksi WS sempat putus lalu tersambung lagi, **selalu re-fetch** REST endpoint aktif (`tasks`, `messages`, `schedules`, `home`) karena event yang lewat saat offline tidak di-replay oleh hub.
3. **Konflik Optimistik Kanban (`409 version_conflict`)**:
   - Setiap `PATCH /tasks/:taskId` sebaiknya menyertakan `version` terakhir yang tampil di UI. Bila dua anggota memindahkan kartu bersamaan, anggota kedua menerima `409`; UI harus me-refresh daftar tugas dan memberi tahu user agar tidak menimpa diam-diam.
4. **Scope yang Sengaja Belum Ada**:
   - Fitur AI Final Day (`F-30`–`F-32`) serta usulan pasca-semifinal kamera/screen share (`FR-20`, `FR-21`) belum diimplementasikan sesuai batas scope Semifinal.
