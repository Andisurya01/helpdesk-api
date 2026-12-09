# helpdesk-api

Backend helpdesk: REST API, WebSocket, dan worker latar dalam satu binary Go (Fiber + pgx + sqlc + goose).
Dokumen produk dan desain ada di [`docs/`](docs/): PRD, skema database, teknologi, tampilan, dan prototipe layar.

## Struktur

```
cmd/api/            server HTTP (port 8095)
cmd/migrate/        menjalankan migrasi skema (goose, file SQL ditanam di binary)
internal/config/    membaca .env dan memvalidasi konfigurasi
internal/db/        koneksi pool PostgreSQL + tes integrasi aturan skema
internal/server/    Fiber: middleware, format error standar, rute
sql/migrations/     skema database (00001–00005), sumber yang sama untuk sqlc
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

`GOOGLE_CLIENT_ID/SECRET` dan SMTP belum diperlukan sampai modul login dibangun. `EMAIL_DRIVER=log` hanya mencetak email ke konsol.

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

### 5. Tes

```powershell
go test ./...
```

Tes di `internal/db` memeriksa aturan skema di `helpdesk_test`: nomor tiket per PT, kontrak tidak tumpang tindih, audit log hanya bisa ditambah. Tes ini dilewati bila `TEST_DATABASE_URL` kosong.

### 6. Jalankan API

```powershell
go run ./cmd/api
```

Cek di browser atau terminal: `http://localhost:8095/health` harus menjawab `{"status":"ok","database":"ok",...}`.

## sqlc

Query ditulis di `sql/queries/*.sql`, kode Go dihasilkan ke `internal/store` dengan `sqlc generate` (konfigurasi di `sqlc.yaml`).
sqlc belum terpasang di laptop ini. Versi `go install` butuh compiler C, jadi pakai binary rilis resminya untuk Windows saat modul pertama dibangun.
