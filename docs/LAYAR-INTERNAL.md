# Rancangan Layar Panel Internal

9 Desember 2026 · Draf pertama · Prototipe yang bisa diklik: `docs/tampilan/internal.html`

Panel internal dipakai kamu dan tim developer seharian, jadi kepadatannya **compact**, banyak informasi per layar, dan bisa dikendalikan dengan keyboard. Semua layar memakai app shell, token, dan komponen dari `TAMPILAN.md`.

## Navigasi

| Kelompok | Menu | Super Admin | Developer |
| --- | --- | --- | --- |
| Kerja | Inbox | ✓ | ✓ (PT/produk yang ditugaskan) |
| | Kanban | ✓ | ✓ |
| | Dashboard | ✓ (semua) | ✓ (angka miliknya dan PT yang ditugaskan) |
| | Issue induk | ✓ | ✓ |
| | Rilis | ✓ | ✓ |
| Data | Klien | ✓ | – |
| | Produk | ✓ | – |
| | Pengumuman | ✓ | – |
| | Laporan | ✓ | – |
| Sistem | Pengaturan | ✓ | Hanya profil dan notifikasi pribadi |

Sidebar atas: logo pemilik, lalu kartu "Panel internal" + peran. Angka di samping Inbox = tiket milik saya yang butuh tindakan.

## 1. Inbox

Layar utama. Tiga kolom di layar lebar:

```
┌ Tampilan ┬──────── Daftar ────────┬──────────── Detail ────────────┬─ Properti ─┐
│ Milik saya│ PTB-0031 Server down  │ PTA-0012 Tombol simpan error   │ Status     │
│ Belum…    │ PTA-0012 …            │ [Balas] [Catatan] [Template]   │ Assignee   │
│ Hampir SLA│ …                     │ percakapan + catatan internal  │ Prioritas  │
│ Menunggu… │                       │ composer                       │ SLA, label │
```

- **Tampilan tersimpan** (bagian atas daftar, chip): Milik saya · Belum di-assign · Hampir lewat SLA · Menunggu klien · Darurat · Semua aktif. Bisa membuat tampilan sendiri dari kombinasi filter.
- **Filter**: PT, produk, jenis, prioritas, status, assignee, label. Urutan: SLA terdekat (bawaan), terbaru, prioritas.
- **Baris daftar**: nomor, judul, PT · produk, prioritas, sisa SLA, avatar assignee, penanda belum dibaca. Tiket Darurat bergaris tepi kiri tebal.
- **Pilih banyak** (checkbox): assign, ubah status, tambah label sekaligus.
- **Detail**:
  - Kepala: nomor, judul (bisa diedit), PT · produk, tombol **Lihat sebagai klien** untuk tiket ini.
  - Kotak keadaan: misalnya "Menunggu klien sejak 2 hari · pengingat terkirim", atau formulir **Estimasi** saat status Estimasi (jam, biaya bila berbayar, lingkup, potong kuota, sisa kuota PT).
  - Percakapan lengkap: balasan publik, **catatan internal** (latar cekung, garis putus-putus), kejadian sistem, referensi Git.
  - **Composer** dengan tab Balas klien / Catatan internal, template balasan (`/`), mention (`@`), lampiran, opsi "kirim dan ubah status ke…".
- **Properti** (kolom kanan): status, assignee (+ Ambil), prioritas, jenis, label, pengikut, SLA (respons pertama dan penyelesaian, sisa waktu, jeda), terdampak, Issue induk, rilis, kolom rahasia (buka dengan konfirmasi, tercatat di audit), catatan waktu (+ catat), tiket terkait, aksi lain (gabung, tautkan, batalkan).
- Layar sedang: kolom Properti pindah ke bawah detail. HP: daftar dulu, ketuk untuk membuka detail, tombol kembali.
- **Shortcut**: `J`/`K` naik-turun, `R` balas, `N` catatan, `A` ambil, `S` ubah status, `L` label, `E` estimasi, `Ctrl+Enter` kirim.

## 2. Kanban

- Pilih produk (atau semua). Kolom = status internal: Baru · Ditinjau · Butuh info · Estimasi · Menunggu persetujuan · Dikerjakan · Review · Siap UAT.
- Kartu: nomor, judul, PT, prioritas, assignee, sisa SLA.
- Seret kartu untuk ubah status. Pindah ke kolom yang butuh data (Estimasi → Menunggu persetujuan) membuka formulir estimasi dulu.
- Kolom yang menunggu klien tampil sedikit pudar (bukan giliran kita).

## 3. Dashboard

- Pilihan periode (7 hari, 30 hari, bulan ini) dan filter PT.
- Kartu angka: tiket masuk, selesai, rata-rata respons pertama, rata-rata penyelesaian, kepatuhan SLA, rating 👍.
- Grafik batang tiket masuk vs selesai per minggu.
- Tabel per PT: tiket aktif, menunggu klien, SLA terlewat, kuota terpakai, kontrak berakhir.
- Beban kerja per developer: tiket aktif per status.
- Kategori teratas: produk/label dengan tiket terbanyak.

## 4. Issue induk

- **Daftar**: judul, produk, jumlah tiket tertaut, jumlah PT terdampak, status.
- **Detail**: deskripsi, daftar tiket tertaut (nomor, PT, status), tombol **Tautkan tiket**, tombol **Selesaikan issue** yang memindahkan semua tiket ke Siap UAT dan memberi notifikasi semua pelapor (dengan pratinjau pesan sebelum dikirim).

## 5. Rilis

- **Daftar** per produk: versi, status (rencana/staging/rilis), jumlah tiket, jumlah PT terpasang.
- **Detail**: catatan rilis dua bahasa, tiket dalam rilis (bisa ditambah dari tiket yang selesai/UAT), daftar PT pemakai dengan status pemasangan dan tombol **Tandai terpasang** per PT (memperbarui versi PT dan memberi tahu pelapor).

## 6. Klien

- **Daftar PT**: kode, nama, jumlah produk, tiket aktif, akun terpakai/batas, kontrak terdekat berakhir, status.
- **Tambah PT**: kode (dikunci setelah ada tiket), nama, logo, batas akun, domain email, Admin Klien pertama (nama + email, langsung diundang).
- **Detail PT** dengan tab:
  - **Produk & kontrak**: Produk Klien (URL, versi), kontrak aktif dan riwayat, mode revisi, kuota, paket SLA; tombol tambah produk/kontrak.
  - **Pengguna**: sama seperti halaman Pengguna di portal, plus tombol Lihat sebagai pengguna ini, reset sesi, ganti Admin.
  - **Akses developer**: siapa saja developer yang ditugaskan ke PT/produk ini.
  - **Kunci widget**: daftar kunci per produk, domain yang diizinkan, buat/cabut.
  - **Aktivitas**: audit log khusus PT ini.

## 7. Produk

- Daftar produk: nama, jenis (Custom/Produk sendiri), jumlah PT pemakai, versi terbaru.
- Detail: info, **field tambahan** (tambah, urutkan, wajib/opsional, berlaku untuk jenis tiket apa), PT pemakai, rilis.

## 8. Pengumuman

- Daftar: jenis, judul, cakupan (produk atau satu PT), waktu mulai/selesai, status (aktif/terjadwal/selesai).
- Form: jenis, cakupan, judul dan isi dua bahasa, waktu mulai/selesai, pratinjau banner seperti yang dilihat klien.

## 9. Laporan

- Pilih PT dan bulan → pratinjau ringkasan → **Unduh PDF**. Ekspor CSV riwayat tiket per PT. Laporan bulanan bisa dijadwalkan otomatis dikirim ke Admin Klien.

## 10. Pengaturan

Tab di kiri (sub-navigasi):

- **SLA dan jam kerja**: paket SLA (tabel target per prioritas), kalender kerja, hari libur.
- **Aturan otomatis**: pengingat butuh info, tutup otomatis, batas buka ulang, balasan di luar jam kerja (dengan isi dua bahasa).
- **Label**: nama, jumlah pemakaian.
- **Template balasan**: judul, isi Indonesia/Inggris, produk, status tujuan.
- **Tim dan akses**: akun internal, peran, penugasan PT/produk, undang developer, cabut akses.
- **Integrasi**: Telegram (chat ID grup, uji kirim), webhook Git.
- **Audit log**: semua aksi penting, filter per pelaku/PT/jenis.
- **Profil dan notifikasi** (juga untuk Developer).

## Mode "Lihat sebagai klien"

Membuka portal klien dengan banner gelap tetap di atas: "Anda melihat sebagai Budi Santoso (PT Andalan Abadi) · hanya baca · Keluar". Semua tombol aksi dinonaktifkan.
