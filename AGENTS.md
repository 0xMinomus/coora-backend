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
