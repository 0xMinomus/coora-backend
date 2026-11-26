# HANDOFF.md — Panduan Integrasi Frontend (`coora-frontend` / Flutter Web)

Tanggal: **2026-11-26** · Backend Branch: `main` · Versi API: **v0.4** · Status: **LIVE Stateful Server (`https://www.coora.tech` / `https://coora.tech` + `https://coora-workspace.vercel.app`)**

Dokumen ini adalah panduan integrasi & perubahan terbaru untuk **Anggra (`coora-frontend`)**. Referensi endpoint lengkap ada di [ENDPOINT.md](ENDPOINT.md) dan spesifikasi OpenAPI di [api/openapi.yaml](api/openapi.yaml).

> **Catatan Deployment & Migrasi (`2026-11-26`)**:  
> Build Windows terbaru (`bin/coora-api.exe`) mencakup perbaikan keamanan (`BE-01`–`BE-09`), fix bug profil (`PATCH /auth/me` parsial), lampiran chat (`image`/`document`/`audio`), Google Forms & Notes, serta push notifikasi taskbar (Web Push RFC 8291/8292). Karena `AUTO_MIGRATE=true`, migrasi `000006` dan `000007` berjalan otomatis saat server restart memakai `DIRECT_URL`.

---

## 1. Base URL & Perubahan Penting (Breaking / Wajib Diperbarui di FE)

- **REST API Base URL**: `https://20-205-4-142.sslip.io` *(semua path API dimulai dengan `/api/v1`, kecuali alias callback `/auth/google/callback`)*
- **WebSocket Base URL (Wajib Bermigrasi ke Tiket Sekali Pakai)**:
  1. Panggil `POST /api/v1/auth/ws-ticket` (header `Authorization: Bearer <access_token>`) → dapat `{"ticket": "...", "expires_in": 30}`.
  2. Konek ke `wss://20-205-4-142.sslip.io/api/v1/workspaces/:workspaceId/ws?ticket=<ws_ticket>` *(fallback `?token=<access_token>` masih aktif sementara agar build FE lama tidak langsung putus, namun **segera dihapus** begitu `coora-frontend` selesai bermigrasi ke `?ticket=`)*.
- **Format Timestamp**: Semua waktu dikirim & diharapkan dalam **ISO 8601 UTC** (mis. `2026-11-26T08:15:00Z`).
- **Daftar Breaking Changes v0.4 untuk `coora-frontend`**:
  1. **Google Drive OAuth (`F-06`)**: `GET /api/v1/google/oauth/url` sekarang mengembalikan **`410 Gone`**. Ganti ke alur tiket: panggil `POST /api/v1/google/oauth/ticket` (Bearer) → buka `https://20-205-4-142.sslip.io` + `start_url` (`/api/v1/google/oauth/start?ticket=...`) di tab baru.
  2. **Google Login OAuth Redirect (`F-01`)**: `GET /api/v1/auth/google/url` sekarang **`410 Gone`**. Wajib pakai `GET /api/v1/auth/google/start` dengan PKCE S256 (lihat §2).
  3. **Hapus Akun (`DELETE /api/v1/auth/me`)**: Kini **wajib** mengirim JSON body `{"confirm_email": "<email_akun>"}` (atau `{"email": "<email_akun>"}`); body kosong ditolak `400`.
  4. **Edit Profil & Workspace Parsial**: `PATCH /api/v1/auth/me` dan `PATCH /api/v1/workspaces/:workspaceId` kini mendukung field parsial (`*string`). Mengirim `{"display_name": "..."}` tidak lagi menghapus `avatar_url` menjadi kosong, dan mengedit `name` workspace tidak menimpa `description`.
  5. **Penurunan Role Owner (`PATCH .../members/:userId`)**: Menurunkan role satu-satunya `owner` ditolak dengan `409 last_owner`.

---

## 2. Alur Masuk: Google-Only + PKCE (`F-01`)

- **Mode Produksi Aktif (`ALLOW_PASSWORD_AUTH=false`)**: `/api/v1/auth/register` dan `/api/v1/auth/login` dinonaktifkan (`403 auth_method_disabled`).

Pilih salah satu dari 2 cara login di Flutter Web:
1. **OAuth Redirect Browser dengan PKCE S256 (Disarankan untuk Web):**
   - Generate random `code_verifier` di client (simpan sementara di `sessionStorage`), lalu hitung `code_challenge = base64url(sha256(code_verifier))` (tanpa padding `=`).
   - Arahkan browser ke:
     `GET https://20-205-4-142.sslip.io/api/v1/auth/google/start?redirect_to=<URL_CALLBACK_FRONTEND>&code_challenge=<CHALLENGE>&code_challenge_method=S256`
     *(backend akan menyetel cookie `coora_oauth_login` dan mengalihkan ke Google).*
   - Setelah login sukses, Google kembali ke backend lalu backend me-redirect ke `<redirect_to>?code=<ONE_TIME_CODE>`.
   - Halaman callback Flutter membaca `code` + `code_verifier` dari storage, lalu memanggil:
     `POST /api/v1/auth/google/exchange` dengan body `{"code": "<ONE_TIME_CODE>", "code_verifier": "<CODE_VERIFIER>"}`.
   - Backend membalas `{access_token, refresh_token, token_type, expires_at, user}` (`code` berlaku 1x, TTL 5 menit).
2. **Langsung dengan Google ID Token (Google Identity Services / `google_sign_in`):**
   - Kirim `POST /api/v1/auth/google` dengan body `{"id_token": "<GOOGLE_ID_TOKEN>"}`.

### Refresh Token & Logout
- Access token berlaku 60 menit; perbarui dengan `POST /api/v1/auth/refresh` (`{"refresh_token"}`). Refresh token bersifat **atomik single-use rotation** dengan reuse/replay family revocation (30 hari). Selalu simpan token baru setiap refresh sukses.
- Saat logout, panggil `POST /api/v1/auth/logout` (`{"refresh_token"}`) lalu hapus sesi lokal.

---

## 3. Peta Layar `F-01` s/d `F-23b` ke Endpoint Backend

| Layar UI | Fitur / Kebutuhan | Endpoint & Keterangan |
| --- | --- | --- |
| **F-01** Masuk | *Lanjutkan dengan Google* | `GET /api/v1/auth/google/start?redirect_to=...&code_challenge=...&code_challenge_method=S256` → `POST /api/v1/auth/google/exchange` (atau `POST /api/v1/auth/google`) |
| **F-02** Beranda Baru Daftar | Checklist 4 langkah & input link undangan | `GET /api/v1/home` (`onboarding`: `has_workspace`, `has_invited_member`, `google_connected`, `has_task`) |
| **F-03** Beranda Berjalan | Tugas lintas workspace, progres %, Jadwal & Voice aktif, Butuh perhatian | `GET /api/v1/home` (`workspaces`, `my_tasks`, `upcoming_schedules`, `active_voice_sessions`, `needs_attention`, `unread_notifications`) |
| **F-04** Buat Workspace | Modal buat kelompok | `POST /api/v1/workspaces` (`{"name","description"}`) |
| **F-05** Undang Anggota | Buat link undangan multi-use | `POST /api/v1/workspaces/:workspaceId/invitations` (Owner) → gabungkan `token` ke link frontend |
| **F-06** Hubungkan Google Drive | Cek & koneksi `drive.file` *(tab baru, bukan iframe)* | Cek `GET /api/v1/google/oauth/status`. Jika belum terhubung: `POST /api/v1/google/oauth/ticket` → buka `GET /api/v1/google/oauth/start?ticket=<ticket>` di tab/window baru |
| **F-07** Buat Tugas Pertama | Tambah tugas awal | `POST /api/v1/workspaces/:workspaceId/tasks` |
| **F-08** / **F-09** Halaman Undangan | Pratinjau undangan sebelum login | `GET /api/v1/invitations/preview?token=<TOKEN>` (`status`: `valid`, `expired`, `revoked`, `accepted`, atau `404`) |
| **F-10** / **F-11** Masuk dari Undangan | Gabung setelah login | Simpan token undangan di storage sebelum OAuth redirect; setelah login panggil `POST /api/v1/invitations/accept` (`{"token"}`) |
| **F-12** Ringkasan Workspace | Detail workspace & file Google | `GET /api/v1/workspaces/:id`, `/members`, `/tasks`, `/schedules`, `/google/files`, `/voice/active` |
| **F-13** Papan Tugas (Kanban) | Filter status / `assignee_id=me`, drag-drop | `GET /workspaces/:id/tasks?...`, `PATCH /workspaces/:id/tasks/:taskId` (**selalu kirim `version`**, tangani `409 version_conflict`) |
| **F-14** / **F-14b** Detail Tugas & Check-in | Progres, blocker, tindak lanjut | `GET`/`POST .../tasks/:taskId/checkins`, `GET .../checkins/blockers`, `PATCH .../checkins/:checkinId` (Owner) |
| **F-15** Chat Kelompok | Teks, Voice Note, **Foto, Dokumen, Audio**, reply/edit/hapus, real-time | `GET`/`POST .../messages`, `POST .../attachments`, `POST .../messages/attachment`, `GET .../attachments/:attachmentId`, `POST .../voice-notes`, `POST .../messages/voice-note`, `GET .../voice-notes/:voiceNoteId`, `PATCH`/`DELETE .../messages/:messageId` + WS `chat.message_*` |
| **F-16** Voice Room | Live audio + online presence | `GET .../voice/active`, `POST .../voice/token` → `livekit_client`; saat keluar wajib panggil `POST .../voice/leave`; `POST .../voice/end` (Owner) |
| **F-17** / **F-18** Kalender Kelompok | Jadwal rapat (`color`), deadline, availability | `GET`/`POST`/`PATCH`/`DELETE .../schedules` (mendukung field `color`), `GET`/`POST`/`DELETE .../availabilities` |
| **F-19** Pusat Notifikasi & **Push Taskbar** | In-app notif, WS live, & **Web Push OS** | `GET /notifications`, `PATCH /notifications/:id/read`, `POST /notifications/read-all`, WS `notification.created`, + `/notifications/push/vapid-public-key`, `POST`/`DELETE /notifications/push/subscribe`, `POST /notifications/push/test` |
| **F-20** File Kelompok & Editor | Docs, Sheets, Slides, **Forms, & Notes** | `GET`/`POST .../google/files` (`type`: `doc\|sheet\|slide\|form\|note`), `POST .../google/files/link`, `DELETE .../google/files/:linkId` |
| **F-21** Pengaturan Workspace | Info workspace, role member, undangan | `PATCH`/`DELETE /workspaces/:id`, `PATCH`/`DELETE .../members/:userId`, `GET`/`POST`/`DELETE .../invitations` (semua Owner-only kecuali keluar sendiri `DELETE .../members/:selfId`) |
| **F-22** / **F-23** Profil, Putus Drive, Hapus Akun | Edit nama/avatar parsial, disconnect Drive, hapus akun | `GET`/`PATCH /api/v1/auth/me`, `DELETE /api/v1/auth/me` (`{"confirm_email"}`), `GET`/`DELETE /api/v1/google/oauth`, `POST /api/v1/auth/logout` |

---

## 4. Cara Gunakan Fitur Baru (`v0.4`) di Frontend

### A. Hubungkan Google Drive via Ticket (`F-06`)
```dart
// 1. Minta tiket sekali pakai (Bearer auth wajib)
// POST /api/v1/google/oauth/ticket -> {"ticket": "...", "start_url": "/api/v1/google/oauth/start?ticket=...", "expires_in": 120}
// 2. Buka di tab browser baru (JANGAN di iframe):
// window.open("https://20-205-4-142.sslip.io" + startUrl, "_blank");
```
Setelah selesai, Google me-redirect ke `GOOGLE_OAUTH_SUCCESS_REDIRECT?google_connected=1` dan frontend me-refresh `GET /api/v1/google/oauth/status`.

### B. Upload & Render Lampiran Chat: Foto, Dokumen, Audio (`F-15`)
- **Upload + kirim sekaligus (1-langkah)**:
  `POST /api/v1/workspaces/:workspaceId/messages/attachment` (`multipart/form-data`)
  - Field file: `file` *(alias `attachment`, `image`, `document`, `audio` juga diterima)* — maks **10 MiB** per file (kuota workspace 200 file / 100 MiB).
  - Field opsional: `channel` (default `"general"`), `content` (caption), `reply_to_id`.
  - Tipe yang didukung (verifikasi magic bytes di server):
    - `image`: PNG, JPEG, GIF, WebP
    - `document`: PDF, DOCX, XLSX, PPTX, DOC, XLS, PPT, ZIP, TXT, CSV, MD, JSON
    - `audio`: WebM, OGG, MP4/M4A, MP3/MPEG, WAV, AAC, FLAC
- **Upload terpisah (2-langkah)**:
  1. `POST /workspaces/:id/attachments` → balas `201`: `{id, kind, file_name, file_url, mime_type, size_bytes}`
  2. `POST /workspaces/:id/messages` JSON:
     `{"channel":"general","message_type":"image"|"document"|"audio","attachment_id":"<id>","content":"caption"}`
- **Render / Download (`GET .../attachments/:attachmentId` atau `.../voice-notes/:voiceNoteId`)**:
  - Agar token JWT tidak terekspos di DOM `<img src>` / `<audio src>`, panggil `POST /api/v1/auth/ws-ticket` → tempelkan `?ticket=<ws_ticket>` pada URL file/audio *(catat: tiket berlaku 30 detik & sekali pakai; untuk audio seekable/`206`, gunakan `Authorization: Bearer` via `fetch`→`Blob URL` atau `?token=<access_token>` jika diperlukan)*.

### C. Google Forms & Google Notes (`F-20`)
- **Buat baru**: `POST /api/v1/workspaces/:workspaceId/google/files`
  ```json
  { "title": "Kuesioner Evaluasi", "type": "form", "role": "writer" }
  ```
  *(nilai `type`: `doc`, `sheet`, `slide`, `form`, `note`)*
- **Tautkan link yang sudah ada**: `POST /api/v1/workspaces/:workspaceId/google/files/link`
  Mendukung URL Google Docs, Sheets, Slides, **Google Forms** (`/forms/d/...` & `/forms/d/e/...`), dan **Google Keep Notes** (`https://keep.google.com/u/0/#NOTE/...`).
- **Rendering di UI**:
  - Untuk `form`: gunakan `preview_url` (`/viewform?embedded=true`) di `iframe` untuk pengisian form, dan tombol `web_view_url` ("Buka di Google") untuk edit form.
  - Untuk `note`: jika dibuat lewat backend (Google Docs mode ringkas `?rm=minimal`), render `embed_url` / `preview_url` di `iframe`; jika tautan eksternal `keep.google.com`, sediakan tombol **"Buka di Google"** (`web_view_url`) karena Keep dapat menolak embed cross-origin.

### D. Notifikasi Taskbar OS via Web Push (`F-19`)
1. Daftarkan Service Worker di Flutter Web (`web/sw.js` atau gabungkan di `flutter_service_worker.js` custom).
2. Ambil VAPID public key dari `GET /api/v1/notifications/push/vapid-public-key` → `{"public_key": "<base64url>"}`.
3. Panggil `registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey })` di browser, lalu kirim hasil JSON subscription ke backend (`endpoint` wajib **HTTPS publik** yang valid dan kunci P-256/`auth` harus valid RFC 8291; satu user maks **20 perangkat**, dan `endpoint` milik akun lain ditolak `409 push_endpoint_conflict`):
   `POST /api/v1/notifications/push/subscribe`
   ```json
   {
     "endpoint": "https://fcm.googleapis.com/...",
     "keys": {
       "p256dh": "...",
       "auth": "..."
     }
   }
   ```
4. **Payload JSON yang dikirim backend ke event `push` Service Worker**:
   ```json
   {
     "title": "Andika (#general)",
     "body": "Tolong cek PR terbaru",
     "kind": "chat_message",
     "workspace_id": "uuid",
     "task_id": "",
     "schedule_id": "",
     "url": "/workspaces/uuid",
     "tag": "chat:uuid"
   }
   ```
   Di event `push` SW: `event.waitUntil(self.registration.showNotification(data.title, { body: data.body, tag: data.tag, data: { url: data.url } }))`.
   Di `notificationclick`: fokus/buka `clients.openWindow(event.notification.data.url)`.
5. Saat user mematikan notifikasi atau logout, panggil `DELETE /api/v1/notifications/push/subscribe` (`{"endpoint": "..."}`). Untuk verifikasi cepat, panggil `POST /api/v1/notifications/push/test`.

---

## 5. Aturan Teknis Penting Saat Integrasi

1. **Google Embed (`F-20`) — Keep-Alive DOM Iframe 1-Tab**:
   - Header Vercel `web/vercel.json` tetap **tidak** memakai `COEP: credentialless` dan `COOP: same-origin` agar iframe Google tidak terblokir (`FINDINGS.md` §5).
   - Simpan instance `<iframe>` yang sudah dibuka dengan `IndexedStack` / `Offstage` per `fileId + previewMode` agar tidak memicu penumpukan pengunjung "Anonim" saat user berpindah antar file/tab.
2. **WebSocket Keepalive & Reconnect**:
   - Kirim teks `"ping"` tiap ~25–30 detik (server membalas `{"type":"pong"}`).
   - Tangani seluruh event baru termasuk `notification.created` dan `chat.message_created` (dengan metadata `attachment_*` & `message_type`).
   - Saat reconnect setelah putus, **selalu re-fetch** REST endpoint aktif (`tasks`, `messages`, `schedules`, `notifications`, `home`).
3. **Konflik Optimistik Kanban (`409 version_conflict`)**:
   - Selalu sertakan `version` pada `PATCH /tasks/:taskId`; jika `409`, refresh papan dan tampilkan notifikasi konflik.
4. **Scope yang Sengaja Belum Ada**:
   - Fitur AI Final Day (`F-30`–`F-32`) serta kamera/screen share (`FR-20`, `FR-21`) belum diimplementasikan di backend.

---

## 6. Diagnostik Error Integrasi & Tindak Lanjut Memori Frontend

1. **Error `"Inline chat file limit is currently 512 KB. Larger files (up to 150 MB) require a backend file upload endpoint."` & `"invalid JSON payload"` saat mengirim Foto/Dokumen (`F-15`)**:
   - **Akar masalah (Frontend workaround lama)**: pesan `512 KB` berasal dari pembatasan UI frontend saat mengirim file secara *inline* (data URI/base64 di dalam JSON `POST /messages`). Pada backend, seluruh request JSON dibatasi **64 KiB** (`MaxBodyBytesMiddleware`), `content` maks **4000 rune**, dan JSON `message_type: "image" | "document" | "audio"` wajib menyertakan `attachment_id` (UUID). Akibatnya payload file JSON inline langsung ditolak dengan `400 validation_error: "invalid JSON payload"` *(dan pada rilis terbaru diperjelas menjadi `413 payload_too_large` jika > 64 KiB)*.
   - **Cara perbaiki di `coora-frontend`**: hapus jalur inline file 512 KB dan gunakan endpoint **`multipart/form-data`** backend yang sudah tersedia (`§4B` di atas):
     - Langsung 1-langkah: `POST /api/v1/workspaces/:workspaceId/messages/attachment` (field `file`, opsional `channel`, `content`, `reply_to_id`).
     - Atau 2-langkah: `POST /workspaces/:id/attachments` → `POST /workspaces/:id/messages` JSON dengan `attachment_id` & `message_type`.
     - **Batas file aktual di backend**: maks **10 MiB** per lampiran foto/dokumen/audio (bukan 150 MB), dengan kuota **200 file / 100 MiB** per workspace *(voice note tetap 5 MiB)*. Pastikan field form bernama `file` (`attachment`, `image`, `document`, `audio` juga diterima) dengan MIME/extension valid (`jpg/png/gif/webp`, `pdf/docx/xlsx/pptx/doc/xls/ppt/zip/txt/csv/md/json`, `webm/ogg/mp4/m4a/mp3/wav/aac/flac`). Jangan mengirim `.svg` atau HTML karena ditolak validasi keamanan (`400`).
2. **Klarifikasi atas Celah dari Memori Frontend (`Memori/frontend/`)**:
   - **Ganti Foto Profil (`F-23c`)**: `PATCH /api/v1/auth/me` kini parsial (mengirim `display_name` saja tidak mereset `avatar_url`), namun backend **belum** menyediakan endpoint upload biner avatar terpisah maupun kolom cadangan foto Google (`google_avatar_url`). `avatar_url` wajib berupa URL `http://`/`https://` — **jangan** mengirim `data:image/...` base64 ke `PATCH /auth/me` karena akan ditolak validasi scheme / batas 64 KiB.
   - **Link Undangan Permanen (`F-05c`)**: saat ini `POST /workspaces/:id/invitations` masih membatasi `expires_in_hours` antara **1–720 jam (maks 30 hari)** dengan `expires_at NOT NULL` (default 72 jam), dan pencabutan manual lewat `DELETE .../invitations/:invitationId`. Link benar-benar permanen tanpa kedaluwarsa belum aktif.
   - **Warna Jadwal Kalender (`F-17b`/`F-18`)**: sudah didukung melalui field `color` (`string`, maks 32 karakter) di `POST`/`PATCH .../schedules`, tersimpan per jadwal untuk seluruh anggota workspace.
