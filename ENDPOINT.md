# ENDPOINT.md — Coora Backend API & Realtime Handoff

Versi: **v0.4.1 (Chat Read Receipts + Username Confirm + Security Remediated)** · Tanggal: 2026-11-27 · Base Path: `/api/v1` · Production Host: `https://20-205-4-142.sslip.io`

Dokumen ini menjadi pegangan integrasi untuk frontend (`coora-frontend` / Flutter Web) beserta salinannya di `0xMinomus/coora-knowledge` (`Memori/backend/ENDPOINT.md`), sementara spesifikasi OpenAPI mesin ada di [api/openapi.yaml](api/openapi.yaml). Seluruh timestamp memakai format **ISO 8601 UTC**.

---

## 1. Format Response & Error Standar

### Sukses
```json
{
  "data": { ... },
  "request_id": "uuid-v4"
}
```

### Error
```json
{
  "error": {
    "code": "validation_error",
    "message": "human-readable message",
    "details": { "field": "optional" },
    "request_id": "uuid-v4"
  }
}
```

Kode error umum: `unauthenticated` (`401`), `invalid_credentials` (`401`), `invalid_token` (`401`), `invalid_google_token` (`401`), `invalid_code` (`401`), `invalid_invitation` (`400`/`404`), `forbidden` (`403`), `auth_method_disabled` (`403`), `not_found` (`404`), `email_taken` (`409`), `version_conflict` (`409`), `google_not_connected` (`409`), `validation_error` (`400`), `livekit_unconfigured` / `google_unconfigured` (`503`), `google_upstream_error` (`502`).

### Autentikasi Header
Semua endpoint terproteksi mewajibkan header:
```http
Authorization: Bearer <access_token>
```

---

## 2. Health Check

| Method | Path | Auth | Keterangan |
| --- | --- | --- | --- |
| `GET` | `/api/v1/health` | Publik | Cek liveness API & ping Supabase PostgreSQL (`200` atau `503`) |

---

## 3. Auth (Google-Only Sign-In + Custom Go JWT/Refresh)

> Kebijakan aktif tim: login hanya memakai **Google Sign-In** (`ALLOW_PASSWORD_AUTH=false` secara default sehingga `/auth/register` dan `/auth/login` mengembalikan `403 auth_method_disabled`).

Dua alur Google Sign-In tersedia:
1. **Google ID Token langsung** (`POST /api/v1/auth/google`): kirim `id_token` dari Google Identity Services / Flutter `google_sign_in`.
2. **OAuth2 Redirect Browser** (`GET /api/v1/auth/google/start` → `/auth/google/callback` → redirect `GOOGLE_LOGIN_SUCCESS_REDIRECT?code=<one_time_code>` → `POST /api/v1/auth/google/exchange`).

| Method | Path | Auth | Body / Query | Response `data` |
| --- | --- | --- | --- | --- |
| `POST` | `/api/v1/auth/google` | Publik | `{"id_token"}` | `{access_token, refresh_token, token_type, expires_at, user}` |
| `GET` | `/api/v1/auth/google/url` | *(Deprecated)* | — | `410 Gone` *(gunakan `/api/v1/auth/google/start` yang mengikat cookie browser)* |
| `GET` | `/api/v1/auth/google/start` | Publik | `?redirect_to=...&code_challenge=...&code_challenge_method=S256` | `302 Found` redirect ke halaman login Google + set cookie `coora_oauth_login` (`HttpOnly; SameSite=Lax`) |
| `GET` | `/auth/google/callback` *(dan `/api/v1/auth/google/callback`)* | Browser Redirect | `?code=...&state=...` | Validasi cookie + nonce sekali pakai → redirect ke frontend `?code=<one_time_code>` |
| `POST` | `/api/v1/auth/google/exchange` | Publik | `{"code","code_verifier"?}` *(sekali pakai, TTL 5 menit)* | `{access_token, refresh_token, token_type, expires_at, user}` |
| `POST` | `/api/v1/auth/ws-ticket` | Bearer | — | `{"ticket":"...","expires_in":30}` *(tiket sekali pakai 30 detik untuk WS & streaming media)* |
| `POST` | `/api/v1/auth/refresh` | Publik | `{"refresh_token"}` (atomik single-use + replay family revocation) | `{access_token, refresh_token, token_type, expires_at, user}` |
| `POST` | `/api/v1/auth/logout` | Publik | `{"refresh_token"}` | `{"logged_out": true}` |
| `GET` | `/api/v1/auth/me` | Bearer | — | `User` object (termasuk `username` unik & `username_changed_at`) |
| `PATCH` | `/api/v1/auth/me` | Bearer | Field parsial opsional: `{"display_name"?, "avatar_url"?, "username"?}` | `User` object (`username`: `[a-z0-9._]{3,20}`, tolak `409 username_taken` bila terpakai; tidak menimpa field yang tidak dikirim) |
| `GET` | `/api/v1/auth/username/check` | Bearer | `?username=<candidate>` | `{"username":"...","available":bool}` |
| `DELETE` | `/api/v1/auth/me` | Bearer | `{"confirm_email"}` *(atau `{"email"}` wajib cocok email akun)* | `{"deleted": true}` *(soft-delete + wipe PII; tolak `409 sole_owner` bila satu-satunya owner workspace beranggota >1)* |
| `POST` | `/api/v1/auth/register` | Publik *(Nonaktif)* | `{"email","password","display_name"}` | `403 auth_method_disabled` bila `ALLOW_PASSWORD_AUTH=false` |
| `POST` | `/api/v1/auth/login` | Publik *(Nonaktif)* | `{"email","password"}` | `403 auth_method_disabled` bila `ALLOW_PASSWORD_AUTH=false` |

---

## 3A. Beranda Lintas Workspace (`F-02` & `F-03`)

| Method | Path | Auth | Body / Query | Response `data` |
| --- | --- | --- | --- | --- |
| `GET` | `/api/v1/home` | Bearer | `?include_completed=true` *(opsional)* | `{onboarding, workspaces, my_tasks, upcoming_schedules, active_voice_sessions, needs_attention, unread_notifications}` |

Keterangan field `GET /api/v1/home`:
- `onboarding`: `{has_workspace, has_invited_member, google_connected, has_task}` (untuk checklist 4 langkah `F-02`).
- `workspaces`: daftar workspace milik user berisi `progress_percent` (0–100), rincian status task, `open_blockers`, dan `active_voice_count`.
- `my_tasks`: tugas lintas workspace yang di-assign ke user (terurut `overdue` → `due_soon` → `upcoming` → `none`).
- `active_voice_sessions`: room voice aktif di workspace user untuk banner "Gabung".
- `needs_attention`: gabungan blocker terbuka (`open`/`acknowledged`) dan tugas overdue.

---

## 4. Workspace, Anggota & Undangan

Semua endpoint `/workspaces/:workspaceId/...` otomatis memvalidasi bahwa user adalah anggota workspace (`403` jika bukan). Endpoint bertanda **(Owner)** hanya boleh diakses role `owner`.

| Method | Path | Role | Body / Query | Response `data` |
| --- | --- | --- | --- | --- |
| `GET` | `/api/v1/workspaces` | Member | — | `Workspace[]` (termasuk `my_role`) |
| `POST` | `/api/v1/workspaces` | Auth | `{"name","description"}` | `Workspace` (pembuat otomatis `owner`) |
| `GET` | `/api/v1/workspaces/:workspaceId` | Member | — | `Workspace` |
| `PATCH` | `/api/v1/workspaces/:workspaceId` | Owner | Field parsial opsional: `{"name"?,"description"?}` | `Workspace` *(mempertahankan field yang tidak dikirim + mengembalikan `my_role`)* |
| `DELETE` | `/api/v1/workspaces/:workspaceId` | Owner | — | `{"deleted": true}` |
| `GET` | `/api/v1/workspaces/:workspaceId/members` | Member | — | `Member[]` (lengkap dengan `username`, `display_name`, `avatar_url`, `role`) |
| `PATCH` | `/api/v1/workspaces/:workspaceId/members/:userId` | Owner | `{"role": "owner" \| "member"}` | `{"updated": true}` *(tolak `409 last_owner` bila menurunkan owner terakhir)* |
| `DELETE` | `/api/v1/workspaces/:workspaceId/members/:userId` | Owner / Self | — | `{"removed": true}` |
| `GET` | `/api/v1/workspaces/:workspaceId/invitations` | Owner | — | `Invitation[]` |
| `POST` | `/api/v1/workspaces/:workspaceId/invitations` | Owner | `{"email"?: "", "role"?: "member", "expires_in_hours"?: 72}` | `{invitation, token}` *(token plaintext hanya dikembalikan sekali saat dibuat)* |
| `DELETE` | `/api/v1/workspaces/:workspaceId/invitations/:invitationId` | Owner | — | `{"revoked": true}` |
| `GET` | `/api/v1/invitations/preview` | Publik | `?token=<invite_token>` | `{status: "valid"\|"expired"\|"revoked"\|"accepted", valid, workspace_id, workspace_name, workspace_description, inviter_name, member_count, role, expires_at}` *(untuk layar pratinjau `F-08`/`F-09` sebelum login)* |
| `POST` | `/api/v1/invitations/accept` | Auth | `{"token"}` | `Workspace` |

---

## 5. Kanban Board & Tasks

Status valid: `not_started`, `in_progress`, `completed`.
Priority valid: `low`, `medium`, `high`.

| Method | Path | Body / Query | Keterangan |
| --- | --- | --- | --- |
| `GET` | `/api/v1/workspaces/:workspaceId/tasks` | `?status=not_started\|in_progress\|completed&assignee_id=<uuid\|me>` (opsional) | Diurutkan `status, position, created_at` |
| `GET` | `/api/v1/workspaces/:workspaceId/tasks/:taskId` | — | Detail satu task |
| `POST` | `/api/v1/workspaces/:workspaceId/tasks` | `{"title","description","status","priority","position","labels":[],"assignee_id","due_at"}` | Broadcast WS `task.created` |
| `PATCH` | `/api/v1/workspaces/:workspaceId/tasks/:taskId` | Field opsional + `"clear_assignee": true`, `"clear_due_at": true`, `"version": <int>` | Jika `version` dikirim & tidak cocok → `409 version_conflict`. Broadcast WS `task.updated` |
| `DELETE` | `/api/v1/workspaces/:workspaceId/tasks/:taskId` | — | Broadcast WS `task.deleted` |

---

## 6. Chat Messages, Voice Notes, & Attachments (Foto, Dokumen, Audio)

| Method | Path | Body / Query | Keterangan |
| --- | --- | --- | --- |
| `GET` | `/api/v1/workspaces/:workspaceId/messages` | `?channel=general&limit=50&before=<RFC3339>` | Pagination mundur berdasarkan `created_at` (`message_type`: `"text" \| "voice_note" \| "image" \| "document" \| "audio"`, lengkap dengan `audio_url` / `attachment_url`, `attachment_name`, `attachment_mime_type`, `attachment_size_bytes`) |
| `POST` | `/api/v1/workspaces/:workspaceId/messages` | JSON `{"channel":"general","message_type":"text"\|"voice_note"\|"image"\|"document"\|"audio","content":"...","voice_note_id":"...","attachment_id":"...","reply_to_id":null}` **atau** `multipart/form-data` (`file`/`audio`/`image`/`document`, `channel`, `content`, `reply_to_id`) | Mendukung pesan teks, voice note, foto (`image`), dokumen (`document`), dan audio (`audio`). Broadcast WS `chat.message_created` + Web Push |
| `POST` | `/api/v1/workspaces/:workspaceId/messages/read` | `{"message_id":"<uuid>"}` | Tandai posisi baca chat secara monoton (`GREATEST(last_read_at, message.created_at)`); `404` bila pesan bukan milik workspace ini. Memancarkan WS `receipt.updated` (hanya bila nilai maju) & membalas `{user_id, last_read_at}` |
| `GET` | `/api/v1/workspaces/:workspaceId/messages/reads` | — | Daftar `{user_id, last_read_at}` anggota workspace yang sudah memiliki posisi baca (`403` jika bukan anggota) |
| `POST` | `/api/v1/workspaces/:workspaceId/attachments` | `multipart/form-data`: field `file`/`attachment`/`image`/`document`/`audio` | Upload lampiran maks **10 MiB** (PNG/JPEG/GIF/WebP, PDF/DOCX/XLSX/PPTX/DOC/XLS/PPT/ZIP/TXT/CSV/MD/JSON, WebM/OGG/MP4/M4A/MP3/WAV/AAC/FLAC; diverifikasi magic bytes). Balas `201`: `{id, kind, file_name, file_url, mime_type, size_bytes}` |
| `POST` | `/api/v1/workspaces/:workspaceId/messages/attachment` | `multipart/form-data`: `file` + opsional `channel`, `content`, `reply_to_id` | Upload & langsung kirim pesan attachment (`image`/`document`/`audio`) dalam 1 request |
| `GET` | `/api/v1/workspaces/:workspaceId/attachments/:attachmentId` | Bearer header, `?ticket=<ws_ticket>`, atau `?token=<jwt>` | Stream/download lampiran (`Accept-Ranges: bytes` / `inline` untuk foto, audio, & PDF) |
| `POST` | `/api/v1/workspaces/:workspaceId/voice-notes` | `multipart/form-data`: field `audio` (atau `file`), opsional `duration_ms` | Upload audio voice note maks **5 MiB** (diverifikasi magic bytes). Balas `201`: `{id, audio_url, mime_type, duration_ms, size_bytes}` |
| `POST` | `/api/v1/workspaces/:workspaceId/messages/voice-note` | `multipart/form-data`: `audio` (atau `file`), opsional `channel`, `duration_ms`, `content`, `reply_to_id` | Upload & langsung kirim pesan `voice_note` dalam 1 request. Broadcast WS `chat.message_created` |
| `GET` | `/api/v1/workspaces/:workspaceId/voice-notes/:voiceNoteId` | Bearer header, `?ticket=<ws_ticket>`, atau `?token=<jwt>` | Stream audio voice note (`Accept-Ranges: bytes` / HTTP `206`, aman untuk HTML5 `<audio>`) |
| `PATCH` | `/api/v1/workspaces/:workspaceId/messages/:messageId` | `{"content":"..."}` | Hanya pengirim asli. Broadcast WS `chat.message_updated` |
| `DELETE` | `/api/v1/workspaces/:workspaceId/messages/:messageId` | — | Hanya pengirim asli (turut menghapus voice note / attachment terkait). Broadcast WS `chat.message_deleted` |

---

## 7. Jadwal Bersama, Availability Rapat (FR-19) & Reminders

| Method | Path | Body | Keterangan |
| --- | --- | --- | --- |
| `GET` | `/api/v1/workspaces/:workspaceId/schedules` | — | Urut `starts_at ASC` |
| `POST` | `/api/v1/workspaces/:workspaceId/schedules` | `{"title","description","starts_at","ends_at","location_or_link","color"?}` | `ends_at > starts_at`. Broadcast WS `schedule.created` |
| `PATCH` | `/api/v1/workspaces/:workspaceId/schedules/:scheduleId` | Field parsial | Broadcast WS `schedule.updated` |
| `DELETE` | `/api/v1/workspaces/:workspaceId/schedules/:scheduleId` | — | Broadcast WS `schedule.deleted` |
| `GET` | `/api/v1/workspaces/:workspaceId/availabilities` | — | Daftar slot ketersediaan anggota |
| `POST` | `/api/v1/workspaces/:workspaceId/availabilities` | `{"slot_start","slot_end","status":"available\|maybe\|unavailable"}` | Broadcast WS `schedule.availability_created` |
| `DELETE` | `/api/v1/workspaces/:workspaceId/availabilities/:availabilityId` | — | Hapus slot milik sendiri |
| `GET` | `/api/v1/workspaces/:workspaceId/reminders` | — | Daftar reminder workspace |
| `POST` | `/api/v1/workspaces/:workspaceId/reminders` | `{"target_type":"task\|schedule","target_id","remind_at"}` | Buat reminder baru |
| `PATCH` | `/api/v1/workspaces/:workspaceId/reminders/:reminderId` | `{"delivery_status":"pending\|sent\|cancelled"}` | Update status delivery |

---

## 7A. Pusat Notifikasi, Pengingat Otomatis, & Push Notifikasi Taskbar (Web Push)

| Method | Path | Auth | Body / Query | Keterangan |
| --- | --- | --- | --- | --- |
| `GET` | `/api/v1/notifications` | Bearer | `?workspace_id=<uuid>&unread_only=true&limit=50` | Mengembalikan `{items, unread_count}` (`workspace_id` wajib UUID bila diisi) |
| `PATCH` | `/api/v1/notifications/:notificationId/read` | Bearer | — | Tandai satu notifikasi sudah dibaca |
| `POST` | `/api/v1/notifications/read-all` | Bearer | `{"workspace_id"?: "..."}` | Tandai semua notifikasi sudah dibaca (`400` jika JSON rusak) |
| `GET` | `/api/v1/notifications/push/vapid-public-key` | Bearer | — | `{"public_key": "<VAPID_P256_BASE64URL>"}` untuk `PushManager.subscribe` di Service Worker |
| `POST` | `/api/v1/notifications/push/subscribe` | Bearer | `{"endpoint","keys":{"p256dh","auth"}}` | Daftarkan perangkat Web Push (`endpoint` wajib HTTPS publik; validasi kunci RFC 8291; tolak `409 push_endpoint_conflict` jika milik user lain & `409 push_quota_exceeded` maks 20 perangkat/akun) |
| `DELETE` | `/api/v1/notifications/push/subscribe` | Bearer | `{"endpoint"?: "..."}` | Hapus subscription Web Push perangkat |
| `POST` | `/api/v1/notifications/push/test` | Bearer | — | Kirim notifikasi Web Push uji coba ke perangkat terdaftar user |
| `POST` | `/api/v1/workspaces/:workspaceId/notifications/sync-deadlines` | Member | `?window_hours=24` | Evaluasi deadline mendekati/terlambat & reminder jatuh tempo (idempoten, skip task `completed`) |
| `POST` | `/api/v1/internal/reminders/process` | `X-Cron-Secret` | — | Endpoint cron global (cocok untuk Vercel Cron) |

---

## 7B. Task Progress Check-ins & Blocker Tracking

| Method | Path | Role | Body / Query | Keterangan |
| --- | --- | --- | --- | --- |
| `GET` | `/api/v1/workspaces/:workspaceId/tasks/:taskId/checkins` | Member | — | Riwayat check-in progres & hambatan untuk tugas |
| `POST` | `/api/v1/workspaces/:workspaceId/tasks/:taskId/checkins` | Member | `{"progress_percent":0..100,"note","has_blocker":bool,"blocker_text","needs_help":bool}` | Jika `has_blocker`/`needs_help`, otomatis berstatus `open` & kirim notifikasi `blocker_reported` |
| `GET` | `/api/v1/workspaces/:workspaceId/checkins/blockers` | Member | `?status=open\|acknowledged\|resolved\|all` | Daftar tugas bermasalah/butuh bantuan di workspace |
| `PATCH` | `/api/v1/workspaces/:workspaceId/checkins/:checkinId` | Owner | `{"blocker_status":"open\|acknowledged\|resolved","coordinator_note"}` | Tindak lanjut & resolusi hambatan; kirim notifikasi `blocker_resolved` |

---

## 8. Real-time: WebSocket & LiveKit Voice *(Live di Stateful Azure VM Host)*

> **Catatan Infrastruktur**: Endpoint WebSocket (`wss://20-205-4-142.sslip.io/api/v1/workspaces/:workspaceId/ws`) & LiveKit voice sudah berjalan di host stateful Azure VM (`coora-api.exe` + Caddy HTTPS/WSS) dengan [Dockerfile](Dockerfile) tetap tersedia bila pindah host.

### A. WebSocket Workspace Events
- **URL**: `wss://20-205-4-142.sslip.io/api/v1/workspaces/:workspaceId/ws?ticket=<ws_ticket>` (disarankan via `POST /api/v1/auth/ws-ticket`; `?token=<access_token>` atau `Authorization: Bearer <access_token>` juga didukung).
- **Format Event Server → Client**:
```json
{
  "event_id": "uuid",
  "type": "task.updated",
  "workspace_id": "uuid",
  "actor_id": "uuid",
  "payload": { ... },
  "timestamp": "2026-11-20T06:00:00Z"
}
```
- **Event Awal & Presence**: Saat terhubung, client langsung menerima `ws.connected` berisi `online_user_ids`; setiap user masuk/keluar memancarkan `presence.updated`. Endpoint REST `GET /api/v1/workspaces/:workspaceId/ws/online` juga tersedia.
- **Jenis Event**: `ws.connected`, `presence.updated`, `typing.updated`, `receipt.updated`, `task.created`, `task.updated`, `task.deleted`, `task.checkin_created`, `task.checkin_updated`, `chat.message_created`, `chat.message_updated`, `chat.message_deleted`, `schedule.created`, `schedule.updated`, `schedule.deleted`, `schedule.availability_created`, `voice.participant_joined`, `voice.participant_left`, `voice.session_ended`, `google.file_linked`, `google.file_unlinked`, `notification.created`.
- **Event Client → Server (`typing.update` & Keepalive)**:
  - Keepalive: kirim string `"ping"` (atau `{"type":"ping"}`) dan menerima `{"type":"pong","timestamp":...}`.
  - Indikator mengetik/merekam: kirim `{"type":"typing.update","payload":{"state":"typing"|"recording"|"idle","channel"?: "general"}}` → server memvalidasi & meneruskan sebagai `typing.updated` (`actor_id` & `payload.user_id` terverifikasi koneksi) ke workspace (dithrottle 1 detik untuk detak berulang `typing`/`recording`). Saat reconnect, frontend wajib fetch ulang REST state terkini (`tasks`, `messages`, `schedules`).

### B. LiveKit Voice Rooms
| Method | Path | Keterangan |
| --- | --- | --- |
| `GET` | `/api/v1/workspaces/:workspaceId/voice/active` | Cek apakah LiveKit terkonfigurasi, sesi voice aktif, dan daftar `participants` saat ini |
| `POST` | `/api/v1/workspaces/:workspaceId/voice/token` | Mencatat peserta bergabung, memancarkan WS `voice.participant_joined`, dan mengembalikan `{livekit_url, room_name, token, expires_at, session, participants}` |
| `POST` | `/api/v1/workspaces/:workspaceId/voice/leave` | Menghapus peserta pemanggil; hanya mengakhiri sesi jika peserta terakhir keluar (`voice.participant_left` / `voice.session_ended`) |
| `POST` | `/api/v1/workspaces/:workspaceId/voice/end` | *(Owner only)* Menutup paksa sesi voice & mengosongkan peserta di workspace |

---

## 9. Google Workspace OAuth & File Links (Docs, Sheets, Slides, Forms, Notes)

Mengikuti temuan `backend.bak/poc-google-embed/FINDINGS.md`:
- OAuth memakai scope `openid email https://www.googleapis.com/auth/drive.file` (token disimpan per user & terenkripsi AES-GCM di DB).
- Halaman login Google **tidak bisa** dibuka di dalam `iframe` — panggil `POST /api/v1/google/oauth/ticket` lalu buka tab baru ke `GET /api/v1/google/oauth/start?ticket=<ticket>`.
- Dokumen `/edit` (`embed_url`) di `iframe` bergantung pada sesi Google; gunakan `preview_url` (`/preview`, untuk Form `/viewform?embedded=true`, dan Note `?rm=minimal`) untuk embed/read-only, serta sediakan selalu tombol **"Buka di Google"** (`web_view_url`).

| Method | Path | Auth | Body / Query | Keterangan |
| --- | --- | --- | --- | --- |
| `POST` | `/api/v1/google/oauth/ticket` | Bearer | — | Mengembalikan `{ticket, start_url, expires_in: 120}` |
| `GET` | `/api/v1/google/oauth/start` | Browser (`?ticket=...`) | `?ticket=<ticket>` | Validasi tiket sekali pakai → set cookie `coora_oauth_drive` → `302` ke Google OAuth |
| `GET` | `/api/v1/google/oauth/url` | *(Deprecated)* | — | `410 Gone` *(gunakan `/oauth/ticket` + `/oauth/start`)* |
| `GET` | `/api/v1/google/oauth/callback` *(atau alias `/auth/google/callback`)* | Browser Redirect | `?code=...&state=...` | Validasi cookie + nonce + kecocokan email akun → simpan refresh token terenkripsi → redirect `GOOGLE_OAUTH_SUCCESS_REDIRECT?google_connected=1` |
| `GET` | `/api/v1/google/oauth/status` | Bearer | — | `{configured, authorized, google_email, granted_scope, has_drive_scope, redirect_url}` |
| `DELETE` | `/api/v1/google/oauth` | Bearer | — | Putuskan koneksi Google milik user |
| `GET` | `/api/v1/workspaces/:workspaceId/google/files` | Member | — | Daftar file Google yang tertaut ke workspace |
| `POST` | `/api/v1/workspaces/:workspaceId/google/files` | Member | `{"title","type":"doc\|sheet\|slide\|form\|note","role":"writer\|reader"}` | Buat file baru di Drive user + share `anyone` + simpan link. Broadcast `google.file_linked` |
| `POST` | `/api/v1/workspaces/:workspaceId/google/files/link` | Member | `{"url_or_id","type"?: "doc\|sheet\|slide\|form\|note","title"?: "..."}` | Tautkan link/ID file Google yang sudah ada (termasuk URL Google Forms & Google Keep Notes) ke workspace |
| `DELETE` | `/api/v1/workspaces/:workspaceId/google/files/:linkId` | Owner / Uploader | — | Hapus tautan file dari workspace |
