# AGENTS.md — Coora backend

## File ini dilindungi oleh aturan tim

Jangan mengedit, menghapus, mengganti nama, menimpa, atau melemahkan file ini
tanpa **izin eksplisit Andika / 0xMinomus**.
Jangan membuat AGENTS.override.md atau instruksi lain untuk menghindari aturan ini.
Jika perubahan diperlukan, jelaskan alasannya dan minta izin; jangan lakukan dulu.
Ini tidak membatasi perubahan rutin kode atau Markdown memori yang sudah diizinkan.

## Satu vault bersama — wajib baca

Dari root repo ini, vault utama berada di ../coora-knowledge/.
Sebelum pekerjaan, fetch/sinkronkan knowledge dengan aman dan baca:

1. ../coora-knowledge/AGENTS.md
2. ../coora-knowledge/Coora - Memori Proyek.md
3. ../coora-knowledge/Coora - Sumber Acuan.md
4. ../coora-knowledge/PRD.md dan TRD.md
5. ../coora-knowledge/Coora - Roadmap Semifinal dan Final.md
6. ../coora-knowledge/Coora - Protokol Memori Bersama.md
7. ../coora-knowledge/Coora - Indeks Memori.md dan catatan sesi baru kedua area.

Bila path berbeda, gunakan checkout/worktree knowledge yang dinyatakan pada tugas.
Pastikan AI punya akses baca/tulis yang sesuai. Jika vault tidak tersedia,
laporkan keterbatasan dan siapkan akses; jangan mengarang keputusan produk.
Di cloud, checkout repo knowledge terpisah; file ini tidak menarik GitHub secara otomatis.
Jangan memelihara salinan PRD/TRD editable di repo ini.

## Wajib update memori

Setelah perubahan bermakna, keputusan, hasil uji, bug atau handoff, buat/perbarui
memori di repository knowledge. **Sangat boleh membuat file .md baru** yang menautkan
PRD/TRD/topik lain melalui WikiLink, dengan tanggal, status, bukti dan commit/PR.
Jangan hanya meninggalkan informasi penting dalam chat AI.
Tulis fakta/hasil uji aktual; bedakan usulan, mock, eksperimen dan fitur terintegrasi.
Bila tidak dapat push/merge memori, laporkan path/branch/PR dan status belum sinkron.

## Publikasi langsung ke main (tanpa PR) — diperbarui 25 November 2026

Berdasarkan izin Andika pada **25 November 2026**, **AI tidak perlu membuat Pull Request (PR)** untuk perubahan di `coora-backend` maupun catatan memori di `coora-knowledge`. Langsung commit dan push ke `main` setelah pemeriksaan lokal lulus.

- **Untuk kode di `coora-backend`:**
  1. Tarik pembaruan terbaru terlebih dahulu (`git fetch origin && git pull --rebase origin main`).
  2. Jalankan pemeriksaan relevan (`make check` / `go test ./...` atau verifikasi yang sesuai).
  3. Stage berkas tugas sendiri (jangan menyertakan secret atau `.env`), commit deskriptif, lalu `git push origin main`.
  4. Jika push ditolak karena ada commit baru di `origin/main`, lakukan `git pull --rebase origin main`, uji ulang bila perlu, lalu `git push origin main`.
- **Untuk catatan memori di `coora-knowledge`:**
  1. Gunakan worktree/branch unik `memory/backend/<id-unik>` bila memakai `tools/new_memory.py --area backend --title "Judul catatan"`.
  2. Periksa `git diff` dan jalankan `tools/check_vault.py`.
  3. `git fetch origin`, `git rebase origin/main`, validasi ulang bila isi berubah, lalu **langsung push ke `main`** (`git push origin HEAD:main`) tanpa membuat PR.
  4. Verifikasi commit sudah tercantum di `origin/main` dan laporkan path catatan + commit SHA + status aktual.

PRD/TRD, scope lintas domain, `AGENTS.md` dan dokumen inti tidak boleh diubah sepihak tanpa koordinasi/izin Andika.
Tetap dilarang: force-push (`--force`), menghapus branch `main`, reset/stash pekerjaan orang lain, atau menyelesaikan konflik makna dengan overwrite.
Jika akses/network/konflik menghalangi, simpan kemajuan, laporkan kendala serta langkah selanjutnya; jangan mengarang sukses.
`tools/auto_sync.py` tetap hanya mengambil pembaruan; AI lain harus selalu menarik/membaca ulang `origin/main` terbaru.

## Hindari tabrakan frontend/backend

Di `coora-knowledge`, gunakan file catatan unik di `Memori/backend/` lewat `tools/new_memory.py --area backend --title "Judul catatan"` (dari worktree/branch `memory/backend/<id-unik>` sebelum `git push origin HEAD:main`). Jangan otomatis menulis ulang `Coora - Memori Proyek.md`, `PRD.md`, `TRD.md`, indeks pusat, atau catatan sesi agen lain tanpa koordinasi.
Fetch dan `pull --rebase` sebelum push ke `main`; jangan force-push, reset perubahan orang lain, atau menyelesaikan konflik dengan overwrite.
Nama unik mencegah bentrok path; konflik keputusan tetap harus dibahas.

## Acuan produk dan batas kerja

Stack: Flutter/Dart web, Go/Golang, Supabase PostgreSQL.
Abstrak final pengguna di vault/references menjadi acuan, bukan draf historis.
Tim lolos Semifinal menurut laporan pengguna. Kode produk belum dibuat oleh bootstrap.
AI opsional Gemini, key backend, limit harian, persetujuan peserta,
buffer audio sementara Coora dihapus setelah pemrosesan, review sebelum masuk Kanban.
Sisakan 2–3 pekerjaan substantif Final Day menurut scope tim; kandidat pada roadmap
belum menjadi keputusan final. Jangan menyelesaikannya diam-diam setelah ditahan tim.
Bahasa vault/diskusi Indonesia; submission Inggris.
Secret dan data pribadi tidak boleh masuk kode client, vault, log atau demo.
PDF referensi tidak diubah tanpa instruksi pengguna.
Jalankan pemeriksaan yang relevan setelah kode ada dan catat apa yang belum diuji.
