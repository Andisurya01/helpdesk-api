# Fondasi Tampilan Helpdesk Klien

9 Desember 2026 · Draf pertama · Pratinjau visual: `docs/tampilan/fondasi.html` (buka langsung di browser)

## Prinsip

1. **Clean dan profesional.** Permukaan polos, garis tipis, tanpa gradasi atau ornamen.
2. **Elegan, tidak tegas.** Hanya ketebalan huruf 400 dan 500; tidak ada bold 600/700.
3. **Compact tapi rapi.** Sudut kecil, jarak kecil yang konsisten, semua ukuran dari token.
4. **Monokrom dulu.** Kedalaman (depth) dan bentuk harus sudah jelas tanpa warna. Warna aksen (biru slate) dan warna status dipasang belakangan lewat token, tanpa mengubah komponen.
5. **Halaman hanya merangkai komponen.** Halaman tidak boleh punya gaya sendiri (tidak ada hex, ukuran, atau radius langsung). Kalau sebuah halaman butuh tampilan baru, yang ditambah adalah varian komponen, bukan CSS di halaman. Dengan begitu semua halaman berikutnya otomatis mengikuti tema.

## Keputusan

| Topik | Keputusan | Tanggal |
| --- | --- | --- |
| Gaya | Clean, profesional, compact | 2026-12-09 |
| Font | Plus Jakarta Sans (400/500); Geist Mono untuk nomor tiket, versi, kode | 2026-12-09 |
| Warna | Monokrom dulu; aksen biru slate `#3B5B8C` dipasang nanti | 2026-12-09 |
| Navigasi | Sidebar yang bisa diciutkan, untuk portal klien dan panel internal | 2026-12-09 |
| Responsif | Portal klien dan panel internal | 2026-12-09 |
| Identitas | Logo pemilik + logo/nama PT (logo pemilik menyusul) | 2026-12-09 |

## Token

Semua nilai di bawah menjadi CSS variable dan dipetakan ke Tailwind 4 (`@theme`) serta variabel shadcn/ui. Komponen hanya membaca token semantik (kolom kiri), tidak pernah skala abu-abu langsung.

### Skala abu-abu (sedikit hangat)

`0 #FFFFFF` · `25 #FBFBFA` · `50 #F6F6F5` · `100 #EEEEEC` · `150 #E5E5E3` · `200 #D6D6D3` · `300 #BBBBB7` · `400 #93938F` · `500 #71716D` · `600 #565653` · `700 #40403E` · `800 #2B2B2A` · `900 #1A1A19` · `950 #121212`

### Token semantik

| Token | Terang | Gelap | Dipakai untuk |
| --- | --- | --- | --- |
| `--bg-page` | 50 | `#111111` | Latar halaman |
| `--bg-sidebar` | 25 | `#141414` | Sidebar |
| `--bg-surface` | 0 | `#1A1A19` | Kartu, tabel, panel |
| `--bg-raised` | 0 + bayangan | `#222221` | Popover, dropdown, dialog |
| `--bg-sunken` | 25 | `#161616` | Kepala tabel, catatan internal, area input besar |
| `--bg-subtle` | 100 | `#262625` | Badge halus, chip filter |
| `--bg-hover` / `--bg-active` | hitam 4% / 7% | putih 4% / 8% | Hover dan item terpilih |
| `--text` | 900 | `#EDEDEC` | Teks utama |
| `--text-2` | 600 | `#A8A8A4` | Teks pendukung |
| `--text-3` | 400 | `#73736F` | Meta, placeholder |
| `--border` | 150 | `#2A2A29` | Garis default |
| `--border-strong` | 200 | `#363635` | Input, tombol sekunder |
| `--primary` / `--on-primary` | 900 / 0 | `#EDEDEC` / `#141414` | Tombol utama |
| `--accent` | = `--primary` | = `--primary` | **Slot warna aksen.** Nanti diisi biru slate |

### Kedalaman (depth)

Tanpa warna, kedalaman dibangun dari tiga hal: tingkat terang permukaan, garis, dan bayangan.

| Tingkat | Contoh | Permukaan | Garis | Bayangan |
| --- | --- | --- | --- | --- |
| 0 Halaman | Latar | `--bg-page` | — | — |
| 1 Sidebar | Navigasi | `--bg-sidebar` | kanan | — |
| 2 Permukaan | Kartu, tabel | `--bg-surface` | `--border` | `--shadow-xs` |
| 3 Melayang | Dropdown, popover, toast | `--bg-raised` | `--border` | `--shadow-md` |
| 4 Modal | Dialog, drawer | `--bg-raised` | `--border` | `--shadow-lg` + latar redup |
| −1 Cekung | Catatan internal, kepala tabel | `--bg-sunken` | `--border` | — |

### Tipografi

| Token | Ukuran / tinggi baris | Ketebalan | Dipakai untuk |
| --- | --- | --- | --- |
| `--fs-xs` | 12 / 16 | 400 | Meta, badge, keterangan |
| `--fs-sm` | 13 / 20 | 400 | Isi panel internal, tabel, tombol |
| `--fs-md` | 14 / 22 | 400 | Isi portal klien, percakapan |
| `--fs-lg` | 16 / 24 | 500 | Judul bagian, judul tiket |
| `--fs-xl` | 20 / 28 | 500 | Judul halaman |

- Judul memakai `letter-spacing: -0.01em`.
- Font mono (Geist Mono) untuk nomor tiket, versi, jam, dan potongan kode, dengan `font-variant-numeric: tabular-nums` di tabel.

### Ukuran, sudut, jarak

| Token | Nilai | Dipakai untuk |
| --- | --- | --- |
| `--radius-sm` | 4px | Badge, checkbox, kbd |
| `--radius-md` | 6px | Tombol, input, item menu |
| `--radius-lg` | 8px | Kartu, dialog, popover |
| `--h-control` | 32px (compact) / 36px (comfortable) | Tombol, input, select |
| `--row` | 36px / 40px | Baris tabel dan daftar |
| Jarak | kelipatan 4px | 4–12px di dalam komponen, 16–24px antar bagian |

**Kepadatan:** panel internal memakai `compact`, portal klien `comfortable` (atribut `data-density` di `<body>`). Komponen yang sama, ukurannya mengikuti token.

## Status dan prioritas tanpa warna

Karena masih monokrom, status dan prioritas dibedakan dengan **bentuk dan ikon**. Saat warna dipasang, bentuk ini tetap dipakai (membantu pengguna buta warna).

| Status untuk klien | Gaya badge | Ikon |
| --- | --- | --- |
| Menunggu jawaban / persetujuan Anda, Silakan dicek | **Solid gelap** (paling menonjol) | lingkaran titik |
| Sedang dikerjakan | Garis tepi | setengah lingkaran |
| Diterima | Halus (latar abu) | lingkaran kosong |
| Selesai | Halus | centang |
| Dibatalkan | Halus, teks pudar | silang |

| Prioritas | Tampilan |
| --- | --- |
| Rendah / Sedang / Tinggi | Ikon batang sinyal: 1 / 2 / 3 batang terisi |
| Darurat | Badge solid gelap dengan ikon peringatan; baris tiket diberi garis tepi kiri tebal |

Catatan internal dibedakan dari balasan publik dengan latar cekung, **garis putus-putus**, dan ikon gembok.

## Layout (app shell)

Satu app shell dipakai portal klien dan panel internal; isi menunya yang berbeda.

```
┌──────────┬───────────────────────────────────────────┐
│ Logo     │ ☰  Breadcrumb        [Cari… Ctrl K]  🔔 👤 │  ← topbar 48px
│ [PT]     ├───────────────────────────────────────────┤
│ Menu     │                                           │
│  ...     │   Judul halaman                 [Aksi]    │
│          │   Konten                                  │
│ « Ciutkan│                                           │
└──────────┴───────────────────────────────────────────┘
```

- **Sidebar** 232px, diciutkan jadi 56px (ikon saja, label muncul sebagai tooltip). Pilihan diciutkan diingat per perangkat.
- **Identitas di sidebar:** logo pemilik di atas. Di portal klien, di bawahnya ada kartu kecil berisi logo dan nama PT. Di panel internal, tulisan "Panel internal".
- **Topbar 48px:** tombol ciutkan/buka menu, breadcrumb, pencarian Ctrl+K, notifikasi, menu user (bahasa, tema, keluar).

### Responsif

| Lebar layar | Sidebar | Konten |
| --- | --- | --- |
| < 768px (HP) | Tersembunyi, muncul sebagai drawer dari kiri dengan latar redup | Satu kolom; padding 16px; list dan detail tiket menjadi dua halaman |
| 768–1279px (tablet, laptop kecil) | Ciut (ikon) sebagai bawaan | Inbox: list + detail berdampingan mulai 1024px |
| ≥ 1280px | Lebar penuh sebagai bawaan, bisa diciutkan | Padding 24px |

Tabel di HP berubah menjadi daftar kartu ringkas. Tombol aksi utama di HP menempel di bawah layar.

## Daftar komponen

**Dasar (`components/ui`, turunan shadcn/ui yang disesuaikan token)**

| Komponen | Varian / catatan |
| --- | --- |
| Button | `primary`, `secondary`, `ghost`, `destructive` (sementara sama dengan secondary + ikon); ukuran `sm`, `md`, `icon` |
| Input, Textarea, Select, Combobox | Status normal, fokus, error, nonaktif |
| Checkbox, Radio, Switch | |
| FormField | Label, teks bantuan, pesan error |
| Badge | `solid`, `outline`, `subtle`, `muted` |
| Avatar | Inisial, foto, ikon Tim Support |
| Card | Dengan/tanpa header dan footer |
| Table / DataTable | Kepala cekung, baris `--row`, sort, pilih banyak, berubah jadi kartu di HP |
| Tabs, Breadcrumb, Pagination | |
| DropdownMenu, Popover, Tooltip | Tingkat 3 |
| Dialog, Sheet (drawer), ConfirmDialog | Tingkat 4 |
| Toast | Tingkat 3, pojok kanan bawah (atas di HP) |
| Alert / Banner | Info, perlu tindakan |
| Skeleton, EmptyState | |
| Kbd | Penanda shortcut |
| CommandPalette | Ctrl+K |

**Komposit aplikasi (`components/app`)**

| Komponen | Isi |
| --- | --- |
| AppShell, Sidebar, Topbar | Layout di atas |
| PageHeader | Judul, deskripsi, aksi |
| StatusBadge | Memetakan status internal → label klien sesuai peran penonton |
| PriorityIndicator | Batang sinyal / badge darurat |
| TicketRow, TicketCard | Baris tiket di tabel dan versi kartu di HP |
| StatusStepper | Progress status di detail tiket klien |
| MessageBubble | `public` / `internal` / `system` |
| Composer | Balas / catatan internal, tempel gambar, lampiran, template |
| AttachmentChip, FileDropzone, ScreenshotAnnotator | |
| SecretField | Kolom rahasia tersamar |
| FilterBar | Chip filter + tampilan tersimpan |
| SlaTimer | Hitung mundur SLA |
| MetricCard, ChartCard | Dashboard |
| KanbanColumn, KanbanCard | |
| NotificationPanel, UserMenu | |
| OrgIdentity | Logo pemilik + logo/nama PT |

## Aturan implementasi

1. Token didefinisikan sekali di `app/globals.css`; mode gelap lewat `[data-theme="dark"]` dan `prefers-color-scheme`.
2. Halaman (`app/**/page.tsx`) hanya merangkai komponen dan memakai utilitas tata letak (flex, grid, gap dari token). Warna, radius, bayangan, dan ukuran huruf hanya boleh muncul di dalam komponen.
3. Lint sederhana di CI: tolak hex warna dan `rounded-[...]`/`text-[...]` bernilai bebas di luar folder `components`.
4. Setiap komponen punya contoh di halaman pratinjau internal (`/dev/komponen`, hanya Super Admin) supaya perubahan token langsung terlihat di semua komponen.

## Hal yang masih terbuka

1. Pemasangan warna: aksen biru slate dan warna status (menunggu klien, dikerjakan, selesai, darurat).
2. Logo pemilik.
3. Ikon: usulan Lucide (bawaan shadcn, sama dengan KCE).
