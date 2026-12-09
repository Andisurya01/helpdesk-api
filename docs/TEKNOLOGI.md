# Teknologi Helpdesk Klien

9 Desember 2026 · Keputusan utama sudah dikunci (lihat tabel di bawah); rincian library masih usulan dan boleh diganti saat implementasi.

Prinsip: **pakai stack KCE** (Go + Fiber + sqlc + PostgreSQL, Next.js + shadcn/ui) karena pemilik dan tim sudah menguasainya, dan **tanpa layanan tambahan** (tidak ada Redis, antrean eksternal, atau WhatsApp berbayar) supaya biaya dan perawatan tetap kecil.

## Keputusan

| Topik | Keputusan | Tanggal |
| --- | --- | --- |
| Backend | Go + Fiber + sqlc + PostgreSQL, seperti KCE | 2026-12-09 |
| Frontend | Next.js + shadcn/ui + Tailwind 4, seperti KCE | 2026-12-09 |
| Repo | Dua repo terpisah seperti KCE: `helpdesk-api` dan `helpdesk-web` | 2026-12-09 |
| Email | SMTP Google Workspace | 2026-12-09 |
| Hosting | Belum ada VPS; pengembangan berjalan lokal dulu. Hosting dibahas di tahap deployment | 2026-12-09 |

## 1. Repo

| Repo | Isi |
| --- | --- |
| `helpdesk-api` | Backend Go: REST API, stream notifikasi (SSE), worker latar, cron, dalam satu binary. Folder `docs/` (PRD, skema, teknologi, tampilan) pindah ke sini saat repo dibuat |
| `helpdesk-web` | Frontend Next.js: portal klien dan panel internal dalam satu aplikasi, dibedakan dari peran user. Widget lapor masalah (fase 4) menjadi folder `widget/` dengan build Vite sendiri |

Kontrak antara keduanya: dokumentasi OpenAPI dari `helpdesk-api`, tipe TypeScript di `helpdesk-web` dibuat dari dokumen itu.

## 2. Backend — `helpdesk-api`

| Teknologi | Fungsi | Catatan |
| --- | --- | --- |
| Go 1.27 | Bahasa | Versi terpasang di laptop |
| Fiber v2 | Framework HTTP | Sama dengan KCE |
| Server-Sent Events (`/notifications/stream`) + PostgreSQL `LISTEN/NOTIFY` | Notifikasi real-time ke semua layar | Tanpa polling dan tanpa dependensi baru: trigger di tabel `notifications` memanggil `pg_notify` setelah commit, API meneruskannya ke browser. Satu arah sudah cukup (browser hanya menerima sinyal); otomatis jalan bila nanti lebih dari satu instance |
| PostgreSQL 18 | Database | Ekstensi `citext`, `pg_trgm`, `btree_gist`; `uuidv7()` bawaan PG 18 |
| pgx v5 + sqlc | Driver dan query bertipe | Sama dengan KCE (`sql/schema`, `sql/query`) |
| goose | Migrasi skema | Dijalankan lewat perintah terpisah, bukan otomatis saat API start |
| go-playground/validator | Validasi request | Sama dengan KCE |
| `golang.org/x/oauth2` + `coreos/go-oidc` | Login Google (OIDC) dan verifikasi ID token | Scope `openid email profile` saja, tidak perlu verifikasi aplikasi oleh Google |
| Sesi di database + cookie httpOnly | Autentikasi | Berbeda dari JWT di KCE: sesi bisa dicabut seketika saat akun dinonaktifkan |
| `wneessen/go-mail` | Kirim email lewat SMTP | Template HTML dua bahasa dengan `html/template`. Driver bisa diganti lewat env: `smtp` atau `log` |
| `SherClockHolmes/webpush-go` | Web Push (VAPID) | Gratis, tanpa pihak ketiga |
| Telegram Bot API (HTTP biasa) | Notifikasi internal | Gratis, tanpa library tambahan |
| `robfig/cron/v3` | Pemindai terjadwal: SLA, pengingat, tutup otomatis, kontrak, ringkasan | |
| Tabel `jobs` + `FOR UPDATE SKIP LOCKED` | Antrean kerja latar dengan retry | Menggantikan Redis/RabbitMQ |
| `crypto/aes` (GCM) bawaan Go | Enkripsi kolom rahasia | Kunci dari environment, ada nomor versi kunci |
| PostgreSQL full-text + `pg_trgm` | Pencarian Ctrl+K dan saran duplikat | Tanpa Elasticsearch/Meilisearch |
| go-pdf/fpdf | Laporan bulanan PDF | Sudah dipakai di KCE |
| excelize + `encoding/csv` | Ekspor data | excelize sudah dipakai di KCE |
| swaggo atau huma | Dokumentasi OpenAPI | Pilih saat setup; dibutuhkan untuk kontrak dengan `helpdesk-web` |
| `log/slog` | Log terstruktur | Bawaan Go |
| `disintegration/imaging` | Thumbnail gambar lampiran | Murni Go, tanpa libvips |

## 3. Frontend — `helpdesk-web`

| Teknologi | Fungsi | Catatan |
| --- | --- | --- |
| Next.js 16 (App Router) + React 19 + TypeScript | Framework | Sama dengan KCE |
| Tailwind CSS 4 + shadcn/ui + Radix | Komponen dan styling | Token dari `TAMPILAN.md` |
| Plus Jakarta Sans + Geist Mono | Font | Lewat `next/font`, di-host sendiri |
| Lucide | Ikon | Bawaan shadcn, sama dengan KCE |
| next-themes | Mode terang/gelap | Sama dengan KCE |
| TanStack Query + TanStack Table | Data server dan tabel tiket | Sama dengan KCE |
| react-hook-form + Zod | Form dan validasi | Sama dengan KCE |
| zustand | State UI ringan | Sama dengan KCE |
| cmdk | Pencarian Ctrl+K | Sudah ada di KCE |
| next-intl | Dua bahasa (Indonesia/Inggris) | |
| openapi-typescript | Tipe API dari dokumen OpenAPI `helpdesk-api` | |
| react-markdown | Menampilkan isi pesan | Editor: textarea + toolbar sederhana |
| react-konva | Coretan di screenshot | |
| `@dnd-kit` | Kanban seret-lepas | |
| Recharts | Grafik dashboard | Sudah ada di KCE |
| sonner | Toast | Sama dengan KCE |
| date-fns + `@date-fns/tz` | Format waktu sesuai zona user | |
| Serwist | PWA: service worker, pasang di HP, terima web push | |

## 4. Widget (fase 4, folder `widget/` di `helpdesk-web`)

| Teknologi | Fungsi | Catatan |
| --- | --- | --- |
| TypeScript murni + Vite (mode library) | Skrip kecil yang ditempel di produk klien | Tanpa React supaya ringan dan tidak bentrok dengan aplikasi klien |
| Shadow DOM | Mengisolasi tampilan widget dari CSS aplikasi klien | |
| modern-screenshot | Screenshot halaman | Alternatif: html2canvas-pro |

## 5. Email lewat Google Workspace

- Pengirim memakai akun khusus, misalnya `support@domainmu`, bukan email pribadi.
- **Tahap lokal:** driver email `log` sebagai bawaan, jadi email hanya ditulis ke log/console dan tidak ada email nyata yang terkirim ke siapa pun. Untuk mencoba tampilan email, kirim lewat SMTP Google hanya ke alamat milik sendiri.
- **Tahap produksi**, pilih saat deployment:
  - `smtp.gmail.com:587` dengan App Password akun pengirim (butuh verifikasi 2 langkah). Batas sekitar 2.000 email per hari per akun; dan/atau
  - layanan SMTP relay Google Workspace (`smtp-relay.gmail.com`), diatur di Admin Console, batas lebih besar.
- Domain wajib punya SPF, DKIM (diaktifkan di Admin Console), dan DMARC supaya email tidak masuk spam.
- Penggabungan email beruntun (PRD: beberapa kejadian dalam 5 menit jadi satu email) dan ringkasan harian/mingguan membantu tetap jauh di bawah batas harian.

## 6. Lingkungan lokal

Docker tidak terpasang di laptop, jadi semua berjalan langsung seperti KCE:

| Bagian | Cara jalan |
| --- | --- |
| PostgreSQL 18 | Cluster lokal yang sudah ada; database baru `helpdesk_dev` dan `helpdesk_test` dengan role sendiri `helpdesk` |
| `helpdesk-api` | `go run ./cmd/api` di port 8095; migrasi dengan perintah goose |
| `helpdesk-web` | `pnpm dev` di port 3005 |
| Email | Driver `log` |
| Lampiran | Folder lokal `storage/` di `helpdesk-api` (diabaikan Git) |
| Google OAuth | Client OAuth jenis "Web application" dengan redirect `http://localhost:8095/auth/google/callback` |
| Web push | Kunci VAPID lokal; browser mengizinkan push di `localhost` |

Port 8095 dan 3005 dipilih supaya tidak bentrok dengan KCE dan POS; boleh diganti.

## 7. Deployment (dibahas nanti)

Belum ada VPS. Yang sudah disiapkan sejak awal supaya pemasangan nanti mudah:

- Semua konfigurasi lewat environment variable, dengan contoh di `.env.example`.
- Penyimpanan lampiran di balik antarmuka `Storage` (disk lokal dulu, bisa pindah ke S3-compatible).
- API satu binary; web bisa `next build` + `next start` atau output standalone.

Hal yang dibahas di tahap deployment: penyedia dan lokasi VPS, reverse proxy (Caddy/Nginx) dan HTTPS, Docker atau tidak, backup `pg_dump` harian ke luar server, domain, dan pengaturan email produksi.

## 8. Testing

| Teknologi | Fungsi |
| --- | --- |
| `go test` + database `helpdesk_test` | Unit dan integrasi API, termasuk suite isolasi PT |
| Playwright | Uji alur utama di browser (buat tiket, persetujuan, UAT) |
| GitHub Actions | Build, lint, test setiap push |
