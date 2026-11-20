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

## Publikasi memori otomatis — wajib setelah pekerjaan bermakna

Andika mengizinkan alur ini pada 20 November 2026. Tanpa menunggu perintah
commit/push tambahan, AI wajib menuntaskan publikasi catatan rutin milik sesi sendiri
ke repository coora-knowledge setelah perubahan bermakna, hasil uji, keputusan atau handoff.
Otomatisasi ini khusus memori knowledge; tidak mengizinkan push kode produk tanpa konteks tugas.

1. Gunakan worktree/branch knowledge unik sesuai area; baca protokol memori terlebih dahulu.
2. Buat catatan Markdown unik melalui tools/new_memory.py; tulis bukti, status, sumber,
   commit/PR kode bila ada, keterbatasan dan handoff. Jangan membuat catatan kosong/berulang.
3. Periksa diff dan staged files agar hanya berkas sesi sendiri yang masuk; jangan ikut
   mengirim secret, data pribadi, pekerjaan orang lain, PDF atau dokumen inti tanpa izin terkait.
   Jalankan tools/check_vault.py; jika lulus, stage path eksplisit dan buat commit deskriptif.
4. Fetch origin, sinkronkan branch dengan origin/main tanpa force-push, validasi ulang jika
   isi berubah, lalu push branch knowledge. Buat atau gunakan PR sesi itu ke main dan
   tunggu pemeriksaan wajib pada head commit terbaru.
5. Untuk PR yang hanya berisi catatan rutin sendiri, tanpa konflik/keputusan terbuka/review
   wajib yang belum terpenuhi, gabungkan melalui PR normal setelah pemeriksaan berhasil.
   Gunakan gh pr merge --squash --match-head-commit SHA_TERUJI; verifikasi state MERGED
   dan commit tercantum pada origin/main. Jangan menyatakan terkirim ke main hanya karena push.
6. Laporkan path catatan, branch, commit dan URL PR beserta status aktual:
   lokal saja, pushed/PR pending, atau merged ke main.

PRD/TRD, scope lintas domain, AGENTS.md dan dokumen inti bukan catatan rutin yang boleh
langsung digabung otomatis. Izin khusus Andika dan koordinasi/review tetap berlaku.
Jangan push langsung ke main, memakai --admin, melemahkan proteksi, force-push, reset/stash
pekerjaan orang lain atau menyelesaikan konflik makna dengan overwrite.
Jika akses/network/auth/tool/CI/review menghalangi, simpan kemajuan, laporkan kendala
serta langkah selanjutnya; jangan mengarang sukses atau mengulang tanpa batas.
Git, Python dan akses GitHub harus tersedia; gunakan gh yang sudah login untuk PR,
atau konektor GitHub yang setara. Tetap patuhi sandbox dan persetujuan environment AI.
Instruksi ini bekerja ketika AI menjalankan tugas, bukan daemon pengunggah semua edit Obsidian.
tools/auto_sync.py tetap hanya mengambil pembaruan; AI lain harus membaca ulang memori terbaru.

## Hindari tabrakan frontend/backend

Gunakan worktree dan branch knowledge sendiri per agen/sesi:
memory/backend/<id-unik>. Jangan berbagi working tree penulis antaragen.
Gunakan tools/new_memory.py --area backend --title "Judul catatan"
dari worktree knowledge; file baru masuk Memori/backend/ dengan timestamp+UUID.
Jangan otomatis menulis ulang Coora - Memori Proyek.md, PRD.md, TRD.md,
indeks pusat, atau catatan sesi agen lain. Perubahan inti perlu koordinasi
dan PR terpisah setelah membaca kedua area.
Fetch sebelum kerja, jalankan tools/check_vault.py, lalu commit file sendiri dan buat PR.
Perubahan rutin tidak perlu approval Andika. Ikuti protokol merge/rebase;
jangan force-push, reset perubahan orang lain, atau menyelesaikan konflik dengan overwrite.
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
