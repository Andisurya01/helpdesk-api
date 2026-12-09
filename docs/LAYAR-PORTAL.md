# Rancangan Layar Portal Klien

9 Desember 2026 · Draf pertama · Prototipe yang bisa diklik: `docs/tampilan/portal.html`

Semua layar memakai app shell, token, dan komponen dari `TAMPILAN.md`, dengan kepadatan **comfortable**. Gaya prototipe ada di `docs/tampilan/fondasi.css`; di aplikasi nanti token yang sama menjadi `@theme` Tailwind 4 dan komponennya menjadi komponen React (shadcn/ui).

## Navigasi

| Menu | Anggota | Pemantau | Admin Klien |
| --- | --- | --- | --- |
| Beranda | ✓ | ✓ | ✓ |
| Tiket | ✓ | ✓ (tanpa buat/balas) | ✓ |
| Produk | ✓ (yang diakses) | ✓ (yang diakses) | ✓ (semua produk PT) |
| Pengguna | – | – | ✓ |
| Kontrak | – | – | ✓ |
| Profil (lewat menu avatar) | ✓ | ✓ | ✓ |

Sidebar atas: logo pemilik, lalu kartu PT (logo, nama PT, peran user). Tombol **Laporkan masalah** selalu ada di topbar (kecuali Pemantau).

## 1. Masuk

- Kartu di tengah: logo pemilik, judul "Masuk ke portal support".
- Tombol **Masuk dengan Google**.
- Pemisah "atau", lalu kolom email + tombol **Kirim link masuk**. Setelah dikirim: "Cek email Anda. Link berlaku 15 menit."
- Pesan bila email belum terdaftar: "Email ini belum terdaftar. Hubungi admin perusahaan Anda."
- Pilihan bahasa di bawah kartu.
- **Terima undangan:** layar yang sama dengan sapaan "Anda diundang ke portal PT …", lalu pilihan masuk dengan Google atau link email.

## 2. Beranda

Urutan dari atas, sesuai kepentingan:

1. Judul "Selamat pagi, Budi" + nama PT.
2. **Pengumuman aktif** (gangguan/maintenance) sebagai banner, bila ada.
3. **Perlu tindakan Anda**: kotak gelap berisi daftar tiket yang menunggu user ini (menunggu jawaban, menunggu persetujuan untuk Admin, silakan dicek), masing-masing dengan tombol langsung ke tiketnya. Hilang bila kosong.
4. **Produk**: kartu per produk (status Normal/Gangguan, tiket aktif, versi). Klik membuka halaman produk.
5. **Update terbaru**: 5 tiket yang terakhir berubah.
6. Khusus Admin: kartu ringkas **kuota bulan ini** per produk dengan mode Kuota.

## 3. Daftar tiket

- Tab: **Perlu tindakan** · **Aktif** · **Selesai** · **Semua**, dengan jumlah.
- Baris filter: cari (nomor/judul), produk, tipe, pelapor ("Saya" / semua).
- Tabel: nomor, judul, produk, tipe, status (label klien), terakhir diperbarui, pelapor.
- Di HP tabel menjadi kartu.
- Kosong: "Belum ada tiket aktif" + tombol Laporkan masalah.

## 4. Laporkan masalah (buat tiket)

Satu halaman dengan bagian berurutan, bukan wizard berlembar, supaya mudah diperiksa ulang sebelum dikirim.

1. **Produk**: kartu pilihan (hanya produk yang diakses). Bila produk sedang Gangguan, muncul catatan "Sedang ada gangguan, kemungkinan sudah kami tangani".
2. **Jenis**: kartu pilihan Bug · Revisi · Fitur baru · Pertanyaan, masing-masing dengan satu kalimat penjelasan. Untuk Revisi/Fitur baru muncul catatan "Akan diestimasi dan perlu persetujuan Admin" (dan sisa kuota bila mode Kuota).
3. **Detail**: judul → saat diketik, panel samping **Mungkin sudah dilaporkan** menampilkan tiket mirip dengan tombol "Saya juga mengalami ini", plus artikel bantuan terkait. Lalu deskripsi. Khusus Bug: lingkungan (production/staging), halaman/menu, langkah, yang diharapkan, yang terjadi. Field tambahan produk tampil di sini.
4. **Lampiran**: area tarik-lepas, tempel Ctrl+V, gambar bisa dicoret sebelum diunggah.
5. **Kolom rahasia** (lipatan tertutup): "Perlu memberi akses login atau server? Isi di sini, akan dihapus otomatis saat tiket selesai."
6. **Prioritas**: pilihan dengan penjelasan; Darurat = "production tidak bisa dipakai".
7. Tombol **Kirim laporan** menempel di bawah. Draf tersimpan otomatis.

Setelah terkirim: halaman konfirmasi dengan nomor tiket, perkiraan respons sesuai SLA (atau pesan di luar jam kerja), tombol "Lihat tiket" dan "Laporkan masalah lain".

## 5. Detail tiket

- **Kepala**: breadcrumb, nomor + judul, badge jenis/prioritas/lingkungan, tombol Ikuti, menu (tutup tiket, salin tautan).
- **Stepper** status versi klien.
- **Kotak tindakan** di atas percakapan, sesuai keadaan:
  - *Menunggu jawaban Anda*: pertanyaan Tim Support + fokus ke kolom balas.
  - *Menunggu persetujuan* (Admin): kartu estimasi (jam, biaya bila berbayar, lingkup, potong kuota dan sisa kuota) + **Setujui** / **Tolak** (wajib alasan). Non-admin melihat "Menunggu persetujuan Admin PT".
  - *Silakan dicek*: **Sudah beres** / **Masih bermasalah** (wajib keterangan) + info tutup otomatis.
  - *Selesai*: rating 👍/👎 + komentar; tombol **Buka kembali** selama 14 hari, setelah itu **Laporkan lanjutan**.
- **Percakapan**: pesan pelapor, balasan "Tim Support", baris kejadian sistem yang relevan untuk klien (status berubah, terpasang di production v1.4.0).
- **Kolom balas** (bukan untuk Pemantau).
- **Panel samping**: info tiket (produk, jenis, prioritas, lingkungan, pelapor, dibuat, terdampak), detail laporan awal (langkah, harapan, kenyataan), lampiran, pengikut, rilis.

## 6. Produk

- **Daftar**: kartu produk seperti beranda, ditambah URL production.
- **Detail produk**: kepala (nama, status, versi terpasang, go-live), tab **Ringkasan** (URL production/staging, pengumuman aktif dan terjadwal, tiket aktif produk ini), **Changelog** (timeline rilis yang terpasang di PT ini, catatan rilis, tiket milik PT di rilis itu), **Bantuan** (artikel knowledge base).

## 7. Pengguna (Admin Klien)

- Kepala: judul, penggunaan akun "7 dari 10 akun", "2 dari 2 admin", tombol **Undang pengguna**.
- Tabel: nama + email, peran, akses produk, status (aktif/diundang/nonaktif), login terakhir, menu baris (ubah peran & akses, jadikan admin, kirim ulang undangan, nonaktifkan).
- **Dialog undang**: nama, email (dicek terhadap domain yang diizinkan), peran (Anggota/Pemantau; Admin hanya bila slot tersedia), centang produk. Pesan jelas bila batas akun tercapai.
- Admin terakhir tidak bisa menonaktifkan atau menurunkan dirinya (tombol tetap ada, menjelaskan alasannya saat diklik).

## 8. Kontrak (Admin Klien)

Per produk, satu kartu:
- Jenis dan periode kontrak, sisa hari.
- Mode revisi dan, bila Kuota, meter pemakaian ("3 dari 5 revisi bulan ini", periode berjalan).
- Target layanan (SLA) per prioritas dan jam kerja.
- Riwayat kontrak sebelumnya (lipatan).

## 9. Profil

- Nama, email (tidak bisa diubah), foto dari Google.
- Bahasa dan zona waktu.
- **Notifikasi**: tabel kejadian × saluran (email, aplikasi, push); notifikasi wajib ditandai dan tidak bisa dimatikan.
- **Perangkat push** terdaftar + tombol aktifkan push di perangkat ini.
- Tombol keluar dari semua perangkat.
