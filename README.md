# helpdesk-api

Backend helpdesk: REST API, WebSocket, dan worker latar dalam satu binary Go (Fiber + pgx + sqlc + goose).
Dokumen produk dan desain ada di [`docs/`](docs/): PRD, skema database, teknologi, tampilan, dan prototipe layar.

## Struktur

```
cmd/api/            server HTTP (port 8095)
cmd/migrate/        menjalankan migrasi skema (goose, file SQL ditanam di binary)
cmd/admin/          perintah pemilik: buat Super Admin, buat PT + Admin Klien pertama
internal/auth/      login Google (OIDC + PKCE), undangan, magic link, sesi di database, /auth/me, logout, pemeriksa Origin
internal/config/    membaca .env dan memvalidasi konfigurasi
internal/db/        koneksi pool PostgreSQL + tes integrasi aturan skema
internal/server/    Fiber: middleware, format error standar, rute
internal/master/    data induk (Super Admin): PT, produk, Produk Klien, akun klien, tim internal, akses developer;
                    juga /org/users untuk Admin Klien mengelola akun PT-nya
internal/account/   profil user yang sedang login (/me/profile)
internal/ticket/    modul tiket: buat, daftar, detail, percakapan, lampiran, alur status, assign
internal/jobs/      antrean kerja latar di tabel jobs (FOR UPDATE SKIP LOCKED, retry bertahap)
internal/mail/      kirim email (driver log atau SMTP) dan template email
internal/notify/    notifikasi tiket: penerima, lonceng, preferensi, email gabungan 5 menit, stream SSE
internal/storage/   penyimpanan file lampiran (disk lokal STORAGE_DIR, bisa diganti S3-compatible)
sql/migrations/     skema database (00001–00007), sumber yang sama untuk sqlc
sql/queries/        query sqlc per modul
scripts/            skrip bantu lokal
```

## Setup lokal (sekali)

Kebutuhan: Go 1.27, PostgreSQL 18 (`uuidv7()` bawaan PG 18).

### 1. Jalankan PostgreSQL

Pastikan server Postgres 18 menyala, lalu cek:

```powershell
& "C:\Program Files\PostgreSQL\18\bin\pg_isready.exe" -h localhost -p 5432
```

### 2. Buat role dan database

Masuk sebagai superuser:

```powershell
& "C:\Program Files\PostgreSQL\18\bin\psql.exe" -h localhost -U postgres -d postgres
```

Lalu jalankan (ganti `PASSWORD_BARU` dengan password buatanmu):

```sql
CREATE ROLE helpdesk WITH LOGIN PASSWORD 'PASSWORD_BARU';
CREATE DATABASE helpdesk_dev  OWNER helpdesk;
CREATE DATABASE helpdesk_test OWNER helpdesk;

\c helpdesk_dev
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS btree_gist;

\c helpdesk_test
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS btree_gist;
\q
```

`helpdesk_test` khusus tes otomatis: isinya boleh dihapus kapan saja.

> Alternatif: langkah 2 dan 3 bisa dikerjakan sekaligus oleh `.\scripts\setup-db-lokal.ps1`. Skrip itu meminta password superuser, membuat role dengan password acak, dan menulis `.env`.

### 3. Isi `.env`

```powershell
Copy-Item .env.example .env
```

Di `.env`:
- Ganti `GANTI_PASSWORD` (dua kali, di `DATABASE_URL` dan `TEST_DATABASE_URL`) dengan password dari langkah 2.
- Isi `ENCRYPTION_KEY` dengan hasil perintah berikut:

```powershell
[Convert]::ToBase64String((1..32 | ForEach-Object { [byte](Get-Random -Maximum 256) }))
```

- Isi `GOOGLE_CLIENT_ID` dan `GOOGLE_CLIENT_SECRET` (lihat [Membuat OAuth client](#membuat-oauth-client-di-google-cloud-console)). Selama belum diisi, gunakan login dev.

SMTP belum diperlukan. `EMAIL_DRIVER=log` hanya mencetak email ke konsol.

### 4. Jalankan migrasi

Database dev:

```powershell
go run ./cmd/migrate up
```

Database tes (pakai URL tes untuk satu perintah ini):

```powershell
$env:DATABASE_URL = (Select-String -Path .env -Pattern '^TEST_DATABASE_URL=(.*)$').Matches[0].Groups[1].Value; go run ./cmd/migrate up; Remove-Item Env:DATABASE_URL
```

Perintah migrasi lain: `status`, `down` (batalkan satu langkah), `reset` (batalkan semua, ditolak di production).

### 5. Buat akun pertama

```powershell
go run ./cmd/admin create-super-admin -email emailgoogle@kamu.id -name "Nama Kamu"
```

Untuk mencoba portal klien, buat juga satu PT dengan Admin Kliennya:

```powershell
go run ./cmd/admin create-client-admin -org PTA -org-name "PT Andalan Abadi" -email email-klien@contoh.id -name "Budi Santoso"
```

User baru berstatus `invited` dan menjadi `active` saat pertama kali masuk.

### 6. Tes

```powershell
go test ./...
```

Tes di `internal/db` dan `internal/auth` (bagian `PgStore`) memakai `helpdesk_test`. Isinya: aturan skema (nomor tiket per PT, kontrak tidak tumpang tindih, audit log hanya bisa ditambah) dan query login/sesi. Tes ini dilewati bila `TEST_DATABASE_URL` kosong.

### 7. Jalankan API

```powershell
go run ./cmd/api
```

Cek di browser atau terminal: `http://localhost:8095/health` harus menjawab `{"status":"ok","database":"ok",...}`.

## Login dan sesi

### Cara kerja

- Login hanya untuk email yang sudah terdaftar. Super Admin pertama dibuat lewat `cmd/admin`. Selanjutnya Super Admin dan Admin Klien menambahkan user lewat aplikasi (modul berikutnya).
- Alur Google: web membuka `/auth/google/login?next=...`, Google mengembalikan ke `/auth/google/callback`, lalu API membuat sesi dan mengarahkan kembali ke web.
- Sesi disimpan di tabel `sessions`. Browser hanya memegang token acak di cookie `hd_session` (httpOnly, SameSite=Lax), dan database hanya menyimpan hash-nya. Sesi berlaku `SESSION_TTL_HOURS` (bawaan 14 hari) dan bisa dicabut kapan saja.
- Login pertama mengubah status user dari `invited` menjadi `active` dan mengikat akun Google-nya. Akun Google lain dengan email yang sama akan ditolak.
- Login ditolak bila email tidak terdaftar, akun nonaktif, undangan kedaluwarsa, PT dikunci, atau email Google belum terverifikasi. Semua percobaan tercatat di `audit_logs`.
- Request yang mengubah data (POST/PUT/PATCH/DELETE) harus berasal dari `WEB_ORIGIN`. Ini perlindungan CSRF.

| Rute | Fungsi |
| --- | --- |
| `GET /auth/google/login?next=/path` | Mulai login Google |
| `GET /auth/google/callback` | Kembali dari Google, buat sesi |
| `GET /auth/me` | User yang sedang login (401 bila belum) |
| `POST /auth/logout` | Cabut sesi |
| `GET /auth/dev/login?email=...` | Hanya bila `DEV_LOGIN=true` di development: masuk tanpa Google |

### Membuat OAuth client di Google Cloud Console

1. Buka https://console.cloud.google.com, lalu buat project baru (mis. `helpdesk`).
2. **APIs & Services → OAuth consent screen**:
   - User type **External**. Pilih **Internal** hanya bila semua pengguna ada di Google Workspace yang sama; klien dari perusahaan lain butuh External.
   - Isi nama aplikasi, email support, dan email developer.
   - Scope cukup `openid`, `email`, `profile`. Scope ini tidak memerlukan verifikasi aplikasi oleh Google.
   - Selama status masih **Testing**, hanya email di **Test users** yang bisa masuk. Sebelum dipakai klien, klik **Publish app**.
3. **APIs & Services → Credentials → Create credentials → OAuth client ID**:
   - Application type: **Web application**.
   - Authorized redirect URIs: `http://localhost:8095/auth/google/callback`. Alamat production ditambahkan saat deployment.
   - Authorized JavaScript origins tidak perlu diisi.
4. Salin **Client ID** dan **Client secret** ke `.env`, di `GOOGLE_CLIENT_ID` dan `GOOGLE_CLIENT_SECRET`. Jangan di-commit.

### Mencoba tanpa Google (opsional)

Isi `DEV_LOGIN=true` di `.env` (API) dan `NEXT_PUBLIC_DEV_LOGIN=true` di `.env.local` (web). Halaman `/masuk` lalu menampilkan form "Masuk (dev)" untuk masuk sebagai email yang sudah terdaftar. Server menolak menyala bila `DEV_LOGIN=true` dipakai di luar `APP_ENV=development`.

## sqlc

Query ditulis di `sql/queries/*.sql`, kode Go dihasilkan ke `internal/store` dengan `sqlc generate` (konfigurasi di `sqlc.yaml`).
sqlc belum terpasang di laptop ini, jadi query auth (`internal/auth/store.go`) sementara ditulis langsung dengan pgx. Versi `go install` butuh compiler C, jadi pakai binary rilis resminya untuk Windows saat modul berikutnya dibangun.
