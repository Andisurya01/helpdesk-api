# Menyiapkan database lokal helpdesk (sekali saja).
# - Membuat role "helpdesk" dengan password acak
# - Membuat database helpdesk_dev dan helpdesk_test beserta extension-nya
# - Menulis .env dari .env.example (password dan ENCRYPTION_KEY diisi otomatis)
#
# Jalankan dari folder helpdesk-api:  .\scripts\setup-db-lokal.ps1
# Skrip meminta password superuser Postgres (tidak disimpan di mana pun).
# Aman dijalankan ulang: role yang sudah ada hanya diganti password-nya, dan .env lama dicadangkan.

param(
    [string]$PgBin = "C:\Program Files\PostgreSQL\18\bin",
    [string]$PgHost = "localhost",
    [int]$Port = 5432,
    [string]$Superuser = "postgres"
)

$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent
$psql = Join-Path $PgBin "psql.exe"
if (-not (Test-Path $psql)) { throw "psql tidak ditemukan di $PgBin. Pakai -PgBin untuk menunjuk folder bin Postgres." }

& (Join-Path $PgBin "pg_isready.exe") -h $PgHost -p $Port | Out-Null
if ($LASTEXITCODE -ne 0) { throw "Postgres di ${PgHost}:$Port belum berjalan." }

$secure = Read-Host "Password superuser '$Superuser'" -AsSecureString
$env:PGPASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure))

function Invoke-Sql([string]$Db, [string]$Sql) {
    $out = & $psql -w -h $PgHost -p $Port -U $Superuser -d $Db -v ON_ERROR_STOP=1 -tAc $Sql
    if ($LASTEXITCODE -ne 0) { throw "Perintah SQL gagal di database $Db." }
    return $out
}

try {
    $chars = [char[]]"abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    $bytes = New-Object byte[] 24; $rng.GetBytes($bytes)
    $appPass = -join ($bytes | ForEach-Object { $chars[$_ % $chars.Length] })

    if ((Invoke-Sql "postgres" "SELECT 1 FROM pg_roles WHERE rolname = 'helpdesk'") -eq "1") {
        Invoke-Sql "postgres" "ALTER ROLE helpdesk WITH LOGIN PASSWORD '$appPass'" | Out-Null
        Write-Host "Role helpdesk sudah ada, password diganti."
    } else {
        Invoke-Sql "postgres" "CREATE ROLE helpdesk WITH LOGIN PASSWORD '$appPass'" | Out-Null
        Write-Host "Role helpdesk dibuat."
    }

    foreach ($db in "helpdesk_dev", "helpdesk_test") {
        if ((Invoke-Sql "postgres" "SELECT 1 FROM pg_database WHERE datname = '$db'") -ne "1") {
            Invoke-Sql "postgres" "CREATE DATABASE $db OWNER helpdesk" | Out-Null
            Write-Host "Database $db dibuat."
        }
        # Extension butuh superuser, jadi dipasang di sini, bukan oleh migrasi.
        Invoke-Sql $db "CREATE EXTENSION IF NOT EXISTS citext; CREATE EXTENSION IF NOT EXISTS pg_trgm; CREATE EXTENSION IF NOT EXISTS btree_gist;" | Out-Null
    }

    $keyBytes = New-Object byte[] 32; $rng.GetBytes($keyBytes)
    $key = [Convert]::ToBase64String($keyBytes)

    $envPath = Join-Path $root ".env"
    if (Test-Path $envPath) {
        Copy-Item $envPath "$envPath.bak" -Force
        Write-Host ".env lama dicadangkan ke .env.bak"
    }
    $content = (Get-Content (Join-Path $root ".env.example") -Raw).Replace("GANTI_PASSWORD", $appPass)
    $content = $content -replace "(?m)^ENCRYPTION_KEY=\s*$", "ENCRYPTION_KEY=$key"
    [IO.File]::WriteAllText($envPath, $content)
    Write-Host ".env ditulis. Lanjutkan dengan:  go run ./cmd/migrate up"
}
finally {
    Remove-Item Env:PGPASSWORD -ErrorAction SilentlyContinue
}
