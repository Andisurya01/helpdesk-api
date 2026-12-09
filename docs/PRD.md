# PRD Helpdesk Klien

9 Desember 2026 · Andi Surya Priyadi · Status: draf pertama, belum ada kode

> Nama aplikasi masih sementara. Skema database ada di `SKEMA-DATABASE.md`, usulan teknologi di `TEKNOLOGI.md`.

## Ringkasan

Helpdesk Klien adalah portal tiket untuk klien-klien perusahaan (PT) yang memakai produk buatan kita. Klien melaporkan bug, meminta revisi, mengusulkan fitur, atau bertanya; kita (developer) melihat, mengerjakan, dan melaporkan hasilnya di satu tempat.

Tiga tujuan yang menjadi ukuran setiap keputusan:

- **Semua laporan tercatat:** tidak ada lagi permintaan klien yang tercecer di WhatsApp atau email.
- **Jelas giliran siapa:** klien dan developer selalu tahu tiket sedang menunggu siapa.
- **Lingkup terkendali:** revisi dan fitur baru disetujui klien secara tertulis sebelum dikerjakan.

## Istilah

| Istilah | Arti |
| --- | --- |
| **PT / Organisasi** | Perusahaan klien. Punya kode unik, misalnya `PTA`. |
| **Produk** | Aplikasi yang kita buat. Jenisnya **Custom** (khusus satu PT) atau **Produk Sendiri** (bisa dipakai banyak PT). |
| **Produk Klien** | Pemakaian satu produk oleh satu PT: URL, versi terpasang, kontrak. Semua tiket terikat ke Produk Klien. |
| **Tiket** | Satu laporan: Bug, Revisi, Fitur Baru, atau Pertanyaan. |
| **Issue Induk** | Masalah internal yang menyatukan tiket-tiket yang sama dari banyak PT pada satu Produk Sendiri. |
| **Rilis** | Satu versi produk (misalnya `v1.4.0`) yang berisi kumpulan tiket. |
| **Tim Support** | Nama yang dilihat klien untuk semua balasan developer. Nama developer tidak pernah tampil ke klien. |

## Pengguna dan hak akses

### Peran

| Sisi | Peran | Dibuat oleh | Ringkasan wewenang |
| --- | --- | --- | --- |
| Internal | **Super Admin** | — (pemilik) | Semua hal, termasuk PT, produk, kontrak, akun siapa pun |
| Internal | **Developer** | Super Admin | Hanya PT atau Produk Klien yang ditugaskan kepadanya |
| Klien | **Admin Klien** | Super Admin (pertama), Admin Klien (kedua) | Kelola akun di PT-nya, lihat semua tiket PT, setujui estimasi |
| Klien | **Anggota** | Admin Klien | Buat dan ikuti tiket di produk yang diizinkan |
| Klien | **Pemantau** | Admin Klien | Hanya melihat tiket di produk yang diizinkan |

### Matriks wewenang

| Aksi | Super Admin | Developer | Admin Klien | Anggota | Pemantau |
| --- | --- | --- | --- | --- | --- |
| Kelola PT, produk, kontrak, SLA | ✓ | – | – | – | – |
| Kelola akun internal | ✓ | – | – | – | – |
| Buat akun klien | ✓ (semua PT) | – | ✓ (PT sendiri) | – | – |
| Lihat tiket | Semua | PT/produk yang ditugaskan | Semua tiket PT | Semua tiket di produk yang diakses | Semua tiket di produk yang diakses |
| Buat tiket | ✓ | ✓ (atas nama klien) | ✓ | ✓ | – |
| Balas publik | ✓ | ✓ | ✓ | ✓ | – |
| Catatan internal, label, assign | ✓ | ✓ | – | – | – |
| Isi estimasi revisi/fitur | ✓ | ✓ | – | – | – |
| Setujui/tolak estimasi | – | – | ✓ | – | – |
| Konfirmasi UAT / tutup tiket | ✓ | ✓ | ✓ | ✓ | – |
| Lihat kontrak dan sisa kuota | ✓ | ✓ | ✓ | – | – |
| Lihat sebagai klien | ✓ | – | – | – | – |

Izin diperiksa di server untuk setiap permintaan. Tampilan hanya menyembunyikan tombol; tampilan bukan pengaman.

### Aturan akun klien

1. Satu akun klien terikat ke **satu PT**.
2. **Admin Klien maksimal 2 per PT.** Admin pertama dibuat Super Admin; Admin Klien boleh mengangkat satu Anggota menjadi Admin kedua.
3. Admin Klien hanya bisa memberi akses ke **produk yang dipakai PT-nya**, dan tidak bisa membuat peran di atas Admin Klien.
4. PT tidak boleh kehilangan Admin terakhirnya: Admin terakhir tidak bisa menonaktifkan atau menurunkan dirinya.
5. **Batas jumlah akun per PT** diatur Super Admin. Akun nonaktif tidak dihitung.
6. **Batasan domain email** opsional per PT, misalnya hanya `@pta.co.id`.
7. Akun hanya **dinonaktifkan**, tidak dihapus, supaya riwayat tiket tetap utuh. Menonaktifkan akun langsung mencabut semua sesinya.
8. Admin Klien otomatis punya akses ke semua produk PT-nya. Anggota dan Pemantau hanya ke produk yang dipilihkan.
9. Semua aksi kelola akun tercatat di audit log dan bisa dilihat Super Admin.
10. Super Admin selalu bisa mengunci PT, mengganti Admin, atau mengaktifkan ulang akun.

### Akses Developer

Developer diberi akses per PT (semua produknya) atau per Produk Klien tertentu. Akses bisa dicabut kapan saja, misalnya setelah anggota tim selesai membantu.

## Login dan akun

- **Cara utama: Google OAuth.** Hanya email yang sudah didaftarkan yang boleh masuk. Login Google dengan email yang belum terdaftar ditolak; tidak ada pendaftaran bebas.
- **Cadangan: magic link.** User memasukkan email, menerima link login sekali pakai (berlaku 15 menit). Untuk klien yang emailnya bukan akun Google.
- Tidak ada password yang disimpan.
- **Undangan:** pembuat akun mengisi nama, email, peran, dan produk. Sistem mengirim email undangan berlaku 7 hari. Undangan bisa dikirim ulang atau dibatalkan.
- **Sesi** disimpan di server (cookie httpOnly) supaya bisa dicabut seketika.
- **Lihat sebagai klien:** Super Admin bisa membuka portal persis seperti user klien tertentu, dalam mode hanya-baca, dengan banner jelas di atas layar. Setiap pemakaian tercatat di audit log.
- **Pengaturan profil:** nama, bahasa (Indonesia/Inggris), zona waktu (bawaan WIB), preferensi notifikasi.

## Master data

### PT / Organisasi

Nama, **kode PT**, logo, alamat, kontak, batas jumlah akun, domain email yang diizinkan, status aktif.

**Kode PT** diisi manual oleh Super Admin: huruf besar dan angka, 2–6 karakter, unik. Kode tidak bisa diubah setelah PT punya tiket pertama, karena kode menjadi bagian nomor tiket.

### Produk

Nama, jenis (Custom / Produk Sendiri), deskripsi, dan:

- **Field tambahan per produk**, misalnya "Nomor Struk" untuk POS atau "NIK Karyawan" untuk aplikasi HR. Tipe: teks, angka, tanggal, pilihan. Bisa wajib atau opsional.
- Produk Custom dicatat milik PT tertentu dan hanya bisa dipasang ke PT itu.

### Produk Klien

URL production dan staging, versi terpasang, tanggal go-live, status aktif, dan kontrak.

### Kontrak

Setiap Produk Klien bisa punya beberapa kontrak berurutan (garansi, lalu maintenance, lalu perpanjangan).

| Isi kontrak | Keterangan |
| --- | --- |
| Jenis | Garansi atau Maintenance |
| Periode | Tanggal mulai dan selesai |
| Paket SLA | Target waktu respons dan penyelesaian per prioritas |
| Mode revisi | **Gratis**, **Kuota**, atau **Berbayar**; bawaan Gratis |
| Kuota | Jumlah dan satuan (tiket atau jam), per bulan atau per masa kontrak |
| Tarif | Untuk mode Berbayar: tarif per jam atau per tiket |

Mode revisi masih dirundingkan, jadi semua mode disiapkan dan pilihannya cukup diganti di kontrak.

- Sisa kuota tampil ke Admin Klien: "Revisi bulan ini: 3 dari 5 terpakai".
- Peringatan saat kuota tinggal 20% dan saat habis. Revisi yang melewati kuota tetap bisa diajukan, dengan catatan "di luar kuota" pada estimasinya.
- Pengingat ke Super Admin 30 hari dan 7 hari sebelum kontrak berakhir.
- Tiket yang dibuat saat tidak ada kontrak aktif tetap diterima, ditandai "di luar kontrak".

## Tiket

### Isi tiket

| Bagian | Keterangan |
| --- | --- |
| Nomor | `KODEPT-0001`, urut per PT, contoh `PTA-0012` |
| Produk | Produk Klien milik PT pelapor |
| Tipe | Bug, Revisi, Fitur Baru, Pertanyaan |
| Prioritas | Rendah, Sedang, Tinggi, Darurat (production mati) |
| Judul dan deskripsi | Wajib |
| Lingkungan | Production atau Staging |
| Halaman / menu | URL atau nama menu |
| Langkah, harapan, kenyataan | Wajib untuk tipe Bug |
| Perangkat dan browser | Diisi otomatis dari browser pelapor |
| Field tambahan produk | Sesuai pengaturan produk |
| Lampiran | Gambar, video, dokumen; screenshot bisa ditempel dengan Ctrl+V |
| Kolom rahasia | Kredensial atau akses, lihat bagian Keamanan |

Form tiket menampilkan pertanyaan sesuai tipe yang dipilih, dan menyimpan draf otomatis.

### Percakapan

- **Balasan publik** terlihat klien dan developer. **Catatan internal** hanya terlihat internal, dengan latar warna berbeda supaya tidak tertukar.
- Teks mendukung format sederhana (tebal, daftar, kode) dan tempel gambar langsung.
- **Mention** `@nama` di catatan internal mengirim notifikasi ke developer itu.
- Semua balasan developer tampil ke klien sebagai **Tim Support**, termasuk di email. Penyamaran ini dilakukan di server.
- **Template balasan** dua bahasa. Saat dipakai, sistem memilih bahasa sesuai bahasa pelapor. Template bisa sekaligus mengubah status.

### Coretan di screenshot

Sebelum mengunggah gambar, user bisa menambah panah, kotak, teks, dan blur area sensitif. Gambar asli tidak disimpan bila user memakai blur.

### Deteksi duplikat dan "Saya juga mengalami"

Saat klien mengetik judul, muncul hingga 5 tiket terbuka yang mirip di produk yang sama dan bisa dilihat klien itu. Klien bisa menekan **Saya juga mengalami ini**: ia menjadi pengikut tiket dan jumlah orang terdampak bertambah. Developer melihat jumlah ini sebagai bahan prioritas.

### Relasi antar tiket

- **Terkait:** dua tiket saling berhubungan.
- **Lanjutan dari:** tiket baru yang dibuat karena tiket lama sudah lewat batas buka ulang.
- **Gabung:** tiket duplikat digabung ke tiket utama. Tiket duplikat berstatus Dibatalkan dengan alasan "duplikat", pelapornya menjadi pengikut tiket utama.
- **Issue Induk:** tiket dari banyak PT pada Produk Sendiri yang sama ditautkan ke satu issue internal. Saat issue diselesaikan, semua tiket di dalamnya pindah ke Siap UAT dan semua pelapor mendapat notifikasi. Issue Induk tidak terlihat klien.

### Kerja developer

- Assign ke developer, atau **Ambil tiket** untuk diri sendiri.
- **Pengikut (watcher):** ikut mendapat notifikasi tanpa di-assign.
- **Label teknis internal:** misalnya `frontend`, `backend`, `database`, `server`. Tidak terlihat klien.
- **Catat waktu:** durasi, tanggal, catatan. Total jam per tiket dipakai untuk kuota satuan jam, tarif, dan laporan.
- **Tampilan beban kerja:** jumlah tiket aktif per developer, dipecah per status dan prioritas.

## Alur status

### Status internal dan label untuk klien

| Status internal | Label untuk klien | Giliran |
| --- | --- | --- |
| Baru | Diterima | Developer |
| Ditinjau | Diterima | Developer |
| Butuh Info | **Menunggu Jawaban Anda** | Klien |
| Estimasi | Diterima | Developer |
| Menunggu Persetujuan | **Menunggu Persetujuan Anda** | Admin Klien |
| Dikerjakan | Sedang Dikerjakan | Developer |
| Review | Sedang Dikerjakan | Developer |
| Siap UAT | **Silakan Dicek** | Klien |
| Selesai | Selesai | — |
| Dibatalkan | Dibatalkan | — |

Status yang menunggu klien ditonjolkan di portal dan dihitung di banner "Perlu tindakan Anda".

### Alur Bug dan Pertanyaan

```
Baru → Ditinjau → Dikerjakan → Review → Siap UAT → Selesai
            ↕
        Butuh Info
```

Pertanyaan boleh langsung ke Selesai setelah dijawab.

### Alur Revisi dan Fitur Baru

```
Baru → Ditinjau → Estimasi → Menunggu Persetujuan → Dikerjakan → Review → Siap UAT → Selesai
                                     ↓ ditolak
                                 Dibatalkan
```

- Estimasi berisi jam, biaya (bila mode Berbayar), catatan lingkup, dan apakah memotong kuota.
- **Hanya Admin Klien** yang bisa menyetujui atau menolak. Keputusan, nama Admin, dan waktunya tersimpan permanen di tiket.
- Developer bisa melewati tahap Estimasi untuk revisi sangat kecil di mode Gratis, dengan catatan alasannya.

### Menutup tiket

Kedua sisi bisa menutup tiket:

- Di status **Silakan Dicek**, klien melihat dua tombol: **Sudah Beres** (ke Selesai) dan **Masih Bermasalah** (kembali ke Dikerjakan, wajib isi keterangan).
- Developer bisa menandai Selesai langsung, misalnya untuk Pertanyaan.
- Klien bisa menutup tiket kapan saja dengan alasan, misalnya "ternyata bukan masalah".
- Setelah Selesai, pelapor diminta rating 👍/👎 dengan komentar opsional.

### Aturan otomatis

| Aturan | Bawaan |
| --- | --- |
| Pengingat ke klien saat Butuh Info tidak dijawab | 2 hari kerja |
| Tutup otomatis Butuh Info tanpa jawaban | 7 hari |
| Tutup otomatis Siap UAT tanpa konfirmasi | 5 hari |
| Batas buka ulang tiket Selesai | 14 hari; lewat itu, buat tiket baru yang tertaut "Lanjutan dari" |
| Balasan otomatis di luar jam kerja | Aktif |

Angka-angka ini bisa diubah Super Admin di pengaturan.

## SLA dan jam kerja

- **Paket SLA** berisi target per prioritas: waktu respons pertama dan waktu penyelesaian.
- **Jam kerja** dan **hari libur** (bawaan libur nasional Indonesia, bisa ditambah cuti bersama). SLA hanya berjalan di jam kerja, kecuali prioritas Darurat yang bisa diatur 24 jam.
- SLA **berhenti** saat tiket menunggu klien (Butuh Info, Menunggu Persetujuan, Siap UAT).
- Respons pertama dihitung dari balasan publik pertama developer, bukan balasan otomatis.
- **Peringatan** saat 80% waktu terpakai, dan saat terlewat (breach): notifikasi ke developer yang di-assign dan Super Admin.
- Tiket yang masuk di luar jam kerja mendapat balasan otomatis: "Tiket diterima di luar jam kerja, akan diproses hari kerja berikutnya."

## Pengumuman dan mode gangguan

- Super Admin membuat pengumuman per produk (berlaku untuk semua PT pemakai) atau per Produk Klien.
- Jenis: **Gangguan**, **Maintenance terjadwal**, **Info**.
- Gangguan aktif membuat kartu produk berstatus "Gangguan" dan menampilkan banner di portal serta di form tiket produk itu.
- Isi pengumuman dua bahasa. Pengumuman berakhir otomatis di waktu selesai, atau ditutup manual.

## Rilis dan changelog

- Rilis dibuat per produk dengan nomor versi. Untuk Produk Sendiri satu rilis bisa dipasang ke banyak PT pada waktu berbeda; untuk produk Custom rilisnya untuk satu PT.
- Tiket dimasukkan ke rilis. Saat rilis dipasang ke production sebuah PT, tiket PT itu di rilis tersebut ditandai **Sudah di Production**, versi terpasang Produk Klien diperbarui, dan pelapor mendapat notifikasi.
- **Changelog** per produk bisa dilihat klien: daftar rilis yang sudah terpasang di PT-nya, dengan catatan rilis dua bahasa dan tiket miliknya.
- **Integrasi Git:** commit atau pull request yang menyebut nomor tiket (misalnya `fix PTA-0012`) otomatis tercatat di tiket sebagai catatan internal.

## Widget lapor masalah

- Skrip kecil yang dipasang di produk klien, menampilkan tombol "Laporkan Masalah".
- Setiap Produk Klien punya **kunci widget** sendiri dan daftar domain yang diizinkan. Kunci bisa dicabut dan dibuat ulang.
- Widget mengirim otomatis: URL halaman, browser, ukuran layar, screenshot (bisa dicoret), error console terakhir, dan identitas user aplikasi klien bila diberikan oleh produk.
- Bila email user widget cocok dengan akun portal di PT itu, tiket tercatat atas namanya. Bila tidak, tiket tercatat sebagai "Laporan widget" dan Admin Klien diberi tahu.

## Notifikasi

Saluran: **email**, **notifikasi di aplikasi** (real-time, tanpa polling), **web push** dari aplikasi yang dipasang (PWA), dan **Telegram bot** khusus internal. Tidak ada WhatsApp.

| Kejadian | Klien | Internal |
| --- | --- | --- |
| Tiket baru | Konfirmasi ke pelapor | Developer yang punya akses; Darurat juga ke Telegram |
| Balasan publik baru | Pelapor, pengikut, Admin Klien (opsional) | Assignee, pengikut |
| Catatan internal / mention | — | Yang di-mention, assignee |
| Status berubah | Pelapor, pengikut | Assignee |
| Butuh persetujuan | Semua Admin Klien PT | — |
| Persetujuan diputuskan | Pelapor | Assignee |
| Tiket di-assign | — | Developer yang di-assign |
| SLA 80% / breach | — | Assignee, Super Admin |
| Pengingat Butuh Info / Siap UAT | Pelapor | — |
| Pengumuman baru | Semua user produk terkait | — |
| Rilis terpasang | Pelapor tiket di rilis itu | — |
| Kuota hampir/sudah habis | Admin Klien | Super Admin |
| Kontrak hampir berakhir | — | Super Admin |

- **Ringkasan email:** mingguan untuk Admin Klien (tiket PT minggu ini), harian untuk internal (tiket mendekati SLA, belum di-assign, menunggu klien terlalu lama).
- Email dikirim dalam bahasa penerima. Beberapa kejadian dalam 5 menit untuk tiket yang sama digabung menjadi satu email.
- Setiap user bisa mematikan saluran per jenis kejadian, kecuali notifikasi wajib (undangan, magic link, butuh persetujuan).

## Dashboard dan laporan

**Internal**
- Daftar tiket dengan filter (PT, produk, tipe, prioritas, status, assignee, label, SLA) dan tampilan tersimpan.
- Tampilan **list + detail berdampingan** dan **Kanban** per produk.
- Kartu ringkas: tiket belum di-assign, mendekati breach, menunggu klien, Darurat aktif.
- PT dan produk dengan tiket terbanyak, tren tiket per minggu, rata-rata waktu respons dan penyelesaian, kepatuhan SLA, rating.

**Klien**
- Halaman utama berupa kartu produk: status (Normal/Gangguan), jumlah tiket aktif, versi terpasang.
- Banner "Perlu tindakan Anda", tombol besar **Laporkan Masalah**, update tiket terbaru.
- Daftar tiket PT dengan filter. Admin Klien juga melihat kontrak dan sisa kuota.

**Laporan**
- **Laporan bulanan per PT** dalam PDF: jumlah tiket per tipe, waktu respons dan penyelesaian, kepatuhan SLA, jam kerja, pemakaian kuota. Bisa dilampirkan ke tagihan maintenance.
- **Ekspor** riwayat tiket per PT ke CSV dan PDF.

## Pencarian dan navigasi

- **Ctrl+K** membuka pencarian cepat: nomor tiket, judul, isi, nama PT, produk.
- Shortcut keyboard internal: `R` balas, `N` catatan internal, `A` assign ke saya, `J`/`K` tiket berikut/sebelumnya.

## Knowledge base

- Artikel panduan dan FAQ per produk, publik untuk klien produk itu atau internal saja.
- Saran artikel muncul di form tiket bersama saran tiket duplikat.
- Developer bisa mengubah solusi tiket menjadi draf artikel.

## Bahasa dan waktu

- Antarmuka, email, dan template tersedia dalam **Bahasa Indonesia** dan **Inggris**, dipilih per user. Bawaan Bahasa Indonesia.
- Isi tiket tidak diterjemahkan.
- Waktu disimpan dalam UTC dan ditampilkan sesuai zona waktu user (bawaan WIB).

## Keamanan dan privasi

- **Isolasi data antar PT:** setiap query klien difilter dengan PT dari sesi. Ada test otomatis khusus yang memastikan user PT A tidak bisa membaca apa pun milik PT B, termasuk lampiran, notifikasi, pencarian, dan saran duplikat.
- **Kolom rahasia:** kredensial disimpan terenkripsi, hanya bisa dibuka developer yang di-assign dan Super Admin, setiap pembukaan tercatat, dan isinya **dihapus otomatis saat tiket Selesai atau Dibatalkan**.
- **Lampiran:** disajikan lewat URL bertanda tangan yang berlaku singkat, ukuran maksimal per file diatur, tipe file dibatasi.
- **Audit log:** login, kelola akun, lihat sebagai klien, buka kolom rahasia, ubah kontrak, hapus/gabung tiket.
- Batas percobaan untuk magic link dan widget (rate limit).
- **Retensi data:** kebijakan berapa lama lampiran dan tiket disimpan setelah kontrak berakhir (angka menunggu keputusan).
- **Ekspor data per PT** saat kontrak berakhir atau atas permintaan klien.

## Kebutuhan non-fungsional

- Responsif untuk HP; bisa dipasang sebagai aplikasi (PWA).
- Perubahan data tampil real-time di semua layar yang terbuka, tanpa polling.
- Mode terang dan gelap.
- Backup database harian, disimpan di luar server.
- Logo PT klien tampil di header portal klien.

## Tahapan

| Fase | Isi |
| --- | --- |
| **1 – MVP** | PT, produk, Produk Klien; peran dan aturan akun (maks 2 Admin, batas akun); Google OAuth + magic link + undangan; tiket inti (nomor per PT, tipe, prioritas, form, lampiran + Ctrl+V, balasan publik/internal, Tim Support, audit); alur status dasar + label klien + tombol UAT + tutup dua sisi; assign/ambil, mention; notifikasi email + di aplikasi; dashboard dasar dua sisi; Ctrl+K; dua bahasa; isolasi data; responsif |
| **2** | Kontrak, mode revisi, kuota; alur estimasi dan persetujuan; SLA, jam kerja, libur, balasan luar jam kerja; aturan otomatis (pengingat, tutup otomatis, buka ulang 14 hari); rating; deteksi duplikat + "Saya juga mengalami"; pengumuman/gangguan; template balasan; label, pengikut, catat waktu; kolom rahasia; field tambahan per produk; coretan screenshot; Pemantau; domain email; lihat sebagai klien; Telegram; PWA + web push |
| **3** | Issue Induk; rilis, changelog, pemasangan per PT; ringkasan email; laporan bulanan PDF; ekspor CSV/PDF; Kanban; beban kerja; shortcut keyboard |
| **4** | Widget lapor masalah; integrasi Git; knowledge base |

## Keputusan

| Topik | Keputusan | Tanggal |
| --- | --- | --- |
| Pembuatan | Dibangun sendiri | 2026-12-09 |
| Produk | Campuran: Custom per PT dan Produk Sendiri untuk banyak PT | 2026-12-09 |
| Tim | Pemilik + tim yang kadang membantu, semuanya developer | 2026-12-09 |
| Mode revisi | Belum diputuskan; disiapkan Gratis / Kuota / Berbayar per kontrak | 2026-12-09 |
| Akun klien | Super Admin membuat Admin Klien; Admin Klien membuat akun terbatas di PT-nya | 2026-12-09 |
| Visibilitas Anggota | Semua tiket di produk yang diakses | 2026-12-09 |
| Admin Klien | Maksimal 2 per PT; Admin kedua diangkat oleh Admin Klien | 2026-12-09 |
| Persetujuan estimasi | Hanya Admin Klien | 2026-12-09 |
| Menutup tiket | Developer dan klien sama-sama bisa | 2026-12-09 |
| Nomor tiket | Per PT, kode PT diisi manual oleh pemilik | 2026-12-09 |
| Login | Google OAuth; cadangan magic link (usulan) | 2026-12-09 |
| Bahasa | Indonesia dan Inggris | 2026-12-09 |
| Notifikasi | Email + di aplikasi (+ web push, Telegram internal); tanpa WhatsApp berbayar | 2026-12-09 |
| Identitas developer | Klien hanya melihat "Tim Support" | 2026-12-09 |
| Ide tambahan 1–20 | Semua diterima | 2026-12-09 |

## Hal yang masih terbuka

1. Nama aplikasi dan domain.
2. Mode revisi final, satuan kuota (tiket atau jam), dan tarif.
3. Angka SLA per prioritas dan jam kerja.
4. Magic link sebagai cadangan login: setuju atau Google saja?
5. Alamat pengirim email (penyedia sudah diputuskan: SMTP Google Workspace, lihat `TEKNOLOGI.md`).
6. Hosting (VPS) dan penyimpanan lampiran produksi, dibahas di tahap deployment; batas ukuran file.
7. Kebijakan retensi data setelah kontrak berakhir.
8. Apakah satu orang bisa menjadi user di dua PT (saat ini: tidak, perlu email berbeda).
