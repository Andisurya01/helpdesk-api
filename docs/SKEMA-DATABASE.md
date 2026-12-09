# Skema Database Helpdesk Klien

9 Desember 2026 · Draf pertama, mengikuti `PRD.md` tanggal yang sama

## Konvensi

- PostgreSQL 18. Nama tabel dan kolom bahasa Inggris, `snake_case`, tabel jamak.
- Primary key `id uuid DEFAULT uuidv7()` (urut waktu, aman diindeks).
- Waktu `timestamptz` dalam UTC. Tanggal kalender `date`.
- Uang `bigint` dalam rupiah. Jam kerja `numeric(6,2)`.
- Nilai pilihan (status, tipe, peran) disimpan sebagai `text` dengan `CHECK`, bukan tipe `ENUM`, supaya menambah nilai cukup dengan migrasi ringan.
- Semua tabel punya `created_at`; tabel yang bisa diubah punya `updated_at`.
- Data tidak dihapus permanen kecuali disebut. Akun dinonaktifkan, tiket dibatalkan, lampiran ditandai `deleted_at`.
- Kolom `organization_id` sengaja **diduplikasi** di `tickets` (walau bisa diturunkan dari `client_products`) supaya filter isolasi PT selalu satu kolom dan terindeks.

Kolom `id`, `created_at`, dan `updated_at` tidak ditulis ulang di setiap tabel di bawah kecuali penting.

## Diagram relasi utama

```mermaid
erDiagram
    organizations ||--o{ users : "akun klien"
    organizations ||--o{ client_products : memakai
    products ||--o{ client_products : dipasang
    client_products ||--o{ contracts : punya
    contracts }o--|| sla_policies : memakai
    client_products ||--o{ tickets : "tiket untuk"
    users ||--o{ tickets : melapor
    tickets ||--o{ ticket_messages : berisi
    ticket_messages ||--o{ attachments : lampiran
    tickets ||--o{ ticket_events : riwayat
    tickets ||--|| ticket_sla : "dipantau"
    tickets }o--o| issues : "issue induk"
    tickets }o--o| releases : "masuk rilis"
    products ||--o{ releases : punya
    releases ||--o{ release_deployments : dipasang
    users ||--o{ user_product_access : akses
    client_products ||--o{ user_product_access : diakses
    users ||--o{ internal_access : ditugaskan
```

---

## 1. Akun dan akses

### `users`

Satu tabel untuk internal dan klien.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `email` | `citext` UNIQUE | Kunci login |
| `name` | `text` | |
| `avatar_url` | `text` NULL | Dari Google |
| `google_sub` | `text` UNIQUE NULL | ID akun Google, terisi saat login Google pertama |
| `user_type` | `text` | `internal` / `client` |
| `internal_role` | `text` NULL | `super_admin` / `developer`; wajib bila internal |
| `organization_id` | `uuid` NULL → organizations | Wajib bila klien |
| `client_role` | `text` NULL | `admin` / `member` / `viewer`; wajib bila klien |
| `status` | `text` | `invited` / `active` / `inactive` |
| `locale` | `text` | `id` / `en`, bawaan `id` |
| `timezone` | `text` | Bawaan `Asia/Jakarta` |
| `telegram_chat_id` | `text` NULL | Hanya internal |
| `last_login_at` | `timestamptz` NULL | |
| `created_by` | `uuid` NULL → users | |
| `deactivated_at`, `deactivated_by` | NULL | |

Aturan:
- `CHECK`: internal ⇒ `internal_role` terisi, `organization_id` dan `client_role` kosong; klien ⇒ sebaliknya.
- **Maksimal 2 Admin Klien aktif per PT** dan **batas jumlah akun** dijaga di service dalam transaksi dengan `SELECT ... FOR UPDATE` pada baris `organizations`, supaya dua permintaan bersamaan tidak sama-sama lolos.
- Indeks: `(organization_id, status)`, `(organization_id) WHERE client_role = 'admin' AND status = 'active'`.

### `user_product_access`

Produk yang boleh diakses Anggota dan Pemantau. Admin Klien tidak perlu baris di sini (otomatis semua produk PT-nya).

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | PK gabungan |
| `client_product_id` | `uuid` → client_products | PK gabungan |
| `granted_by` | `uuid` → users | |
| `created_at` | `timestamptz` | |

Service memastikan `client_products.organization_id` = `users.organization_id`.

### `internal_access`

Penugasan Developer ke PT atau Produk Klien. Super Admin tidak perlu baris.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | |
| `organization_id` | `uuid` NULL → organizations | Akses ke semua produk PT |
| `client_product_id` | `uuid` NULL → client_products | Akses ke satu Produk Klien |
| `granted_by` | `uuid` → users | |
| `revoked_at` | `timestamptz` NULL | Riwayat akses tetap tersimpan |

`CHECK`: tepat satu dari `organization_id` atau `client_product_id` terisi.

### `invitations`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | Akun berstatus `invited` |
| `token_hash` | `bytea` UNIQUE | SHA-256 dari token; token asli hanya ada di email |
| `expires_at` | `timestamptz` | 7 hari |
| `accepted_at`, `revoked_at` | NULL | |
| `sent_by` | `uuid` → users | |

### `login_tokens`

Magic link.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | |
| `token_hash` | `bytea` UNIQUE | |
| `expires_at` | `timestamptz` | 15 menit |
| `used_at` | NULL | Sekali pakai |
| `request_ip` | `inet` | |

### `sessions`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | |
| `token_hash` | `bytea` UNIQUE | Isi cookie httpOnly |
| `view_as_user_id` | `uuid` NULL → users | Mode "lihat sebagai klien", hanya-baca |
| `ip`, `user_agent` | | |
| `expires_at`, `last_seen_at`, `revoked_at` | | Menonaktifkan user mencabut semua sesinya |

### `push_subscriptions`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | |
| `endpoint` | `text` UNIQUE | |
| `p256dh`, `auth` | `text` | Kunci Web Push |
| `user_agent` | `text` | Untuk menampilkan "perangkat terdaftar" |
| `last_used_at` | | Dihapus bila endpoint ditolak (410) |

### `notification_preferences`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | PK gabungan |
| `event_type` | `text` | Misalnya `ticket.reply`, `ticket.status_changed` |
| `channel` | `text` | `email` / `in_app` / `push` / `telegram` |
| `enabled` | `boolean` | Tidak ada baris = pakai bawaan |

---

## 2. Organisasi dan produk

### `organizations`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `code` | `text` UNIQUE | `CHECK (code ~ '^[A-Z0-9]{2,6}$')`; dikunci setelah ada tiket |
| `name` | `text` | |
| `logo_path` | `text` NULL | Kunci file di penyimpanan |
| `address`, `email`, `phone` | NULL | Kontak PT |
| `allowed_email_domains` | `text[]` | Kosong = bebas |
| `max_users` | `int` NULL | NULL = tanpa batas |
| `ticket_seq` | `int` DEFAULT 0 | Penghitung nomor tiket |
| `status` | `text` | `active` / `locked` / `inactive` |
| `notes` | `text` NULL | Catatan internal |

### `products`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `name` | `text` | |
| `slug` | `text` UNIQUE | |
| `kind` | `text` | `custom` / `own` |
| `owner_organization_id` | `uuid` NULL → organizations | Wajib bila `custom` |
| `description` | `text` NULL | |
| `archived_at` | NULL | |

### `client_products`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `organization_id` | `uuid` → organizations | |
| `product_id` | `uuid` → products | |
| `production_url`, `staging_url` | `text` NULL | |
| `installed_version` | `text` NULL | Diperbarui saat rilis dipasang |
| `go_live_date` | `date` NULL | |
| `status` | `text` | `active` / `inactive` |

UNIQUE `(organization_id, product_id)`. Untuk produk `custom`, service memastikan `organization_id` = `products.owner_organization_id`.

### `contracts`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `client_product_id` | `uuid` → client_products | |
| `kind` | `text` | `warranty` / `maintenance` |
| `starts_on`, `ends_on` | `date` | |
| `sla_policy_id` | `uuid` NULL → sla_policies | |
| `revision_mode` | `text` | `free` / `quota` / `paid`, bawaan `free` |
| `quota_unit` | `text` NULL | `ticket` / `hour` |
| `quota_amount` | `numeric(8,2)` NULL | |
| `quota_period` | `text` NULL | `monthly` / `contract` |
| `rate_amount` | `bigint` NULL | Tarif rupiah untuk mode `paid` |
| `rate_unit` | `text` NULL | `hour` / `ticket` |
| `notes` | `text` NULL | |

Kontrak aktif = `CURRENT_DATE BETWEEN starts_on AND ends_on`. Exclusion constraint (`btree_gist`) mencegah dua kontrak tumpang tindih untuk Produk Klien yang sama.

**Pemakaian kuota** tidak disimpan, tetapi dihitung:
- satuan `ticket`: jumlah tiket dengan `counts_against_quota = true` dan `approved_at` di periode berjalan;
- satuan `hour`: jumlah `time_logs.minutes` dari tiket tersebut di periode berjalan.

### `product_custom_fields`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `product_id` | `uuid` → products | |
| `key` | `text` | UNIQUE per produk, dipakai di `tickets.custom_fields` |
| `label_id`, `label_en` | `text` | |
| `field_type` | `text` | `text` / `number` / `date` / `select` |
| `options` | `jsonb` NULL | Pilihan untuk `select` |
| `required` | `boolean` | |
| `applies_to_types` | `text[]` | Tipe tiket yang memakai field ini |
| `sort_order`, `active` | | |

### `widget_keys`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `client_product_id` | `uuid` → client_products | |
| `key_prefix` | `text` | Ditampilkan, misalnya `wk_PTA_3f9a` |
| `key_hash` | `bytea` UNIQUE | |
| `allowed_origins` | `text[]` | Domain produk klien |
| `revoked_at` | NULL | |

---

## 3. SLA dan jam kerja

### `business_calendars`, `business_hours`, `holidays`

| Tabel | Kolom penting |
| --- | --- |
| `business_calendars` | `name`, `timezone` |
| `business_hours` | `calendar_id`, `weekday` (1–7), `opens_at` `time`, `closes_at` `time` |
| `holidays` | `calendar_id` NULL (NULL = berlaku untuk semua kalender), `date`, `name` |

### `sla_policies`, `sla_targets`

| Tabel | Kolom penting |
| --- | --- |
| `sla_policies` | `name`, `calendar_id` → business_calendars |
| `sla_targets` | PK `(sla_policy_id, priority)`, `first_response_minutes`, `resolution_minutes`, `around_the_clock` `boolean` (untuk Darurat) |

### `ticket_sla`

Satu baris per tiket, diisi saat tiket dibuat dari kontrak aktif.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `ticket_id` | `uuid` PK → tickets | |
| `sla_policy_id` | `uuid` | Disalin saat tiket dibuat |
| `first_response_due_at` | `timestamptz` | |
| `first_responded_at` | NULL | |
| `resolution_due_at` | `timestamptz` | Digeser setiap kali SLA dilanjutkan dari jeda |
| `paused_at` | NULL | Terisi saat tiket menunggu klien |
| `paused_seconds` | `int` | Total jeda |
| `warned_at` | NULL | Peringatan 80% sudah dikirim |
| `first_response_breached`, `resolution_breached` | `boolean` | |

Indeks parsial `(resolution_due_at) WHERE paused_at IS NULL AND NOT resolution_breached` untuk pemindai SLA.

---

## 4. Tiket

### `tickets`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `organization_id` | `uuid` → organizations | Duplikasi sengaja untuk isolasi |
| `client_product_id` | `uuid` → client_products | |
| `number` | `int` | Urut per PT, UNIQUE `(organization_id, number)` |
| `ticket_no` | `text` UNIQUE | `PTA-0012`, disimpan agar mudah dicari |
| `type` | `text` | `bug` / `revision` / `feature` / `question` |
| `priority` | `text` | `low` / `medium` / `high` / `urgent` |
| `status` | `text` | `new` / `triage` / `need_info` / `estimating` / `awaiting_approval` / `in_progress` / `in_review` / `ready_for_uat` / `resolved` / `cancelled` |
| `title` | `text` | |
| `description` | `text` | Markdown |
| `environment` | `text` NULL | `production` / `staging` |
| `page_url` | `text` NULL | |
| `steps`, `expected`, `actual` | `text` NULL | Wajib untuk `bug` (dijaga service) |
| `client_info` | `jsonb` NULL | Browser, OS, ukuran layar, error console dari widget |
| `custom_fields` | `jsonb` | Nilai field tambahan produk |
| `source` | `text` | `portal` / `widget` / `internal` |
| `reporter_id` | `uuid` NULL → users | NULL bila laporan widget tanpa akun |
| `reporter_label` | `text` NULL | Nama/email dari widget bila tanpa akun |
| `assignee_id` | `uuid` NULL → users | Harus internal |
| `issue_id` | `uuid` NULL → issues | Issue Induk |
| `merged_into_id` | `uuid` NULL → tickets | Bila digabung |
| `release_id` | `uuid` NULL → releases | |
| `contract_id` | `uuid` NULL → contracts | Kontrak saat tiket dibuat; NULL = di luar kontrak |
| `estimate_hours` | `numeric(6,2)` NULL | |
| `estimate_amount` | `bigint` NULL | Mode berbayar |
| `estimate_note` | `text` NULL | Lingkup pekerjaan |
| `estimated_by`, `estimated_at` | NULL | |
| `counts_against_quota` | `boolean` DEFAULT false | |
| `over_quota` | `boolean` DEFAULT false | Diajukan saat kuota habis |
| `approval_decision` | `text` NULL | `approved` / `rejected` |
| `approved_by`, `approved_at`, `approval_note` | NULL | `approved_by` harus Admin Klien PT yang sama |
| `affected_count` | `int` DEFAULT 1 | Pelapor + "Saya juga mengalami" |
| `out_of_hours` | `boolean` | Dibuat di luar jam kerja |
| `resolved_at` | NULL | |
| `closed_by` | `uuid` NULL → users | |
| `close_reason` | `text` NULL | `client_confirmed` / `client_closed` / `developer_resolved` / `auto_uat` / `auto_need_info` / `rejected` / `duplicate` / `invalid` |
| `reopen_count` | `int` DEFAULT 0 | |
| `deployed_at` | NULL | Terpasang di production PT ini |
| `waiting_since` | `timestamptz` NULL | Kapan mulai menunggu klien; dipakai pengingat dan tutup otomatis |
| `last_public_activity_at` | `timestamptz` | Urutan "update terbaru" di portal klien |
| `search` | `tsvector` GENERATED | Dari `ticket_no`, `title`, `description`, konfigurasi `simple` |

Indeks:
- `(organization_id, status, last_public_activity_at DESC)` untuk portal klien.
- `(client_product_id, status)`, `(assignee_id, status)`, `(issue_id)`, `(release_id)`.
- GIN `(search)` untuk Ctrl+K.
- GIN `(title gin_trgm_ops)` (ekstensi `pg_trgm`) untuk saran duplikat: `similarity(title, $1) > 0.3` dalam produk yang sama dan status terbuka.

**Penomoran tiket** dalam satu transaksi dengan pembuatan tiket:
```sql
UPDATE organizations SET ticket_seq = ticket_seq + 1
WHERE id = $1 RETURNING code, ticket_seq;
-- ticket_no = code || '-' || lpad(ticket_seq::text, 4, '0')
```
Baris PT terkunci sampai transaksi selesai, jadi nomor tidak pernah ganda. Di atas 9999 nomor tetap jalan (`PTA-10000`).

### `ticket_messages`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `ticket_id` | `uuid` → tickets | |
| `author_id` | `uuid` NULL → users | NULL = pesan sistem |
| `visibility` | `text` | `public` / `internal` |
| `kind` | `text` | `message` / `system` / `auto_reply` / `git` |
| `body` | `text` | Markdown |
| `template_id` | `uuid` NULL → reply_templates | |
| `edited_at`, `deleted_at` | NULL | |

Indeks `(ticket_id, created_at)`. Penyamaran "Tim Support" dilakukan di API: pesan dari user internal dikirim ke klien tanpa `author_id` dan nama.

### `message_mentions`

PK `(message_id, user_id)`. Hanya untuk catatan internal.

### `attachments`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `ticket_id` | `uuid` → tickets | |
| `message_id` | `uuid` NULL → ticket_messages | NULL = lampiran deskripsi awal |
| `uploaded_by` | `uuid` NULL → users | |
| `storage_key` | `text` UNIQUE | Path di penyimpanan |
| `file_name`, `mime_type` | `text` | |
| `size_bytes` | `bigint` | |
| `width`, `height` | `int` NULL | Gambar |
| `annotated` | `boolean` | Hasil coretan |
| `visibility` | `text` | Mengikuti pesannya |
| `deleted_at` | NULL | |

### `ticket_secrets`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `ticket_id` | `uuid` → tickets | |
| `label` | `text` | Misalnya "Akses cPanel" |
| `ciphertext`, `nonce` | `bytea` | AES-256-GCM |
| `key_version` | `int` | Untuk rotasi kunci |
| `created_by` | `uuid` → users | |
| `purged_at` | NULL | Saat tiket selesai: `ciphertext` dan `nonce` dikosongkan, baris tetap ada sebagai jejak |

Setiap pembukaan tercatat di `audit_logs`.

### `ticket_events`

Riwayat perubahan per tiket (timeline).

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `ticket_id` | `uuid` → tickets | |
| `actor_id` | `uuid` NULL → users | NULL = sistem |
| `event_type` | `text` | `status_changed`, `assigned`, `priority_changed`, `estimated`, `approved`, `merged`, `reopened`, `released`, ... |
| `old_value`, `new_value` | `jsonb` NULL | |
| `visible_to_client` | `boolean` | Misalnya ganti assignee tidak terlihat klien |

Indeks `(ticket_id, created_at)`.

### Tabel pendukung tiket

| Tabel | Kolom | Keterangan |
| --- | --- | --- |
| `ticket_watchers` | PK `(ticket_id, user_id)`, `source` | `source`: `manual` / `affected` / `merged` / `mention` |
| `ticket_links` | `ticket_id`, `related_ticket_id`, `link_type` | `related` / `follow_up_of`; UNIQUE pasangan + tipe |
| `labels` | `name` UNIQUE, `color` | Internal |
| `ticket_labels` | PK `(ticket_id, label_id)` | |
| `ticket_ratings` | `ticket_id` PK, `user_id`, `value` (`up`/`down`), `comment` | Satu rating per tiket; tiket dibuka ulang menghapus rating lama |
| `time_logs` | `ticket_id`, `user_id`, `work_date`, `minutes`, `note` | |
| `git_references` | `ticket_id`, `provider`, `repository`, `ref_type` (`commit`/`pull_request`), `ref`, `url`, `title` | UNIQUE `(ticket_id, provider, repository, ref)` |

### `issues`

Issue Induk, hanya internal.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `product_id` | `uuid` → products | Harus `kind = own` |
| `title`, `description` | | |
| `status` | `text` | `open` / `resolved` |
| `created_by`, `resolved_at`, `resolved_by` | | |

---

## 5. Rilis

### `releases`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `product_id` | `uuid` → products | |
| `version` | `text` | UNIQUE `(product_id, version)` |
| `notes_id`, `notes_en` | `text` NULL | Catatan rilis dua bahasa |
| `status` | `text` | `planned` / `staging` / `released` |
| `created_by` | `uuid` → users | |

### `release_deployments`

Pemasangan satu rilis ke production satu PT.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `release_id` | `uuid` → releases | PK gabungan |
| `client_product_id` | `uuid` → client_products | PK gabungan |
| `deployed_at` | `timestamptz` | |
| `deployed_by` | `uuid` → users | |

Saat baris ini dibuat: `client_products.installed_version` diperbarui, dan tiket PT tersebut dengan `release_id` ini mendapat `deployed_at`. Changelog klien = rilis yang punya baris di sini untuk Produk Klien miliknya.

---

## 6. Pengumuman, template, knowledge base

### `announcements`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `kind` | `text` | `incident` / `maintenance` / `info` |
| `product_id` | `uuid` NULL → products | Semua PT pemakai produk |
| `client_product_id` | `uuid` NULL → client_products | Satu PT saja |
| `title_id`, `title_en`, `body_id`, `body_en` | `text` | |
| `starts_at`, `ends_at` | `timestamptz` | `ends_at` NULL = sampai ditutup |
| `closed_at`, `created_by` | | |

`CHECK`: tepat satu dari `product_id` atau `client_product_id` terisi. Status kartu produk "Gangguan" = ada `incident` aktif.

### `reply_templates`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `title` | `text` | |
| `body_id`, `body_en` | `text` | |
| `product_id` | `uuid` NULL → products | NULL = semua produk |
| `sets_status` | `text` NULL | Status tujuan saat template dipakai |
| `shared` | `boolean` | Bisa dipakai semua developer |
| `created_by` | `uuid` → users | |

### `kb_articles`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `product_id` | `uuid` NULL → products | |
| `visibility` | `text` | `public` / `internal` |
| `locale` | `text` | `id` / `en` |
| `translation_of_id` | `uuid` NULL → kb_articles | Pasangan bahasa |
| `title`, `slug`, `body` | `text` | |
| `status` | `text` | `draft` / `published` |
| `source_ticket_id` | `uuid` NULL → tickets | |
| `search` | `tsvector` GENERATED | |

---

## 7. Notifikasi, pekerjaan latar, audit, pengaturan

### `notifications`

Notifikasi di aplikasi.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `user_id` | `uuid` → users | |
| `organization_id` | `uuid` NULL | Untuk pengecekan isolasi |
| `ticket_id` | `uuid` NULL → tickets | |
| `event_type` | `text` | |
| `payload` | `jsonb` | Teks siap tampil, sudah disamarkan untuk klien |
| `read_at` | NULL | |

Indeks `(user_id, read_at, created_at DESC)`.

### `jobs`

Antrean pekerjaan latar di PostgreSQL: kirim email, web push, Telegram, ringkasan, PDF.

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `kind` | `text` | `email.send`, `push.send`, `telegram.send`, `digest.weekly`, `report.monthly`, ... |
| `payload` | `jsonb` | |
| `dedupe_key` | `text` NULL | UNIQUE parsial bila belum selesai; dipakai menggabungkan email beruntun |
| `run_at` | `timestamptz` | |
| `attempts`, `max_attempts` | `int` | |
| `locked_at`, `locked_by` | NULL | Diambil worker dengan `FOR UPDATE SKIP LOCKED` |
| `done_at`, `failed_at`, `last_error` | NULL | |

Pemindai terjadwal (SLA, pengingat, tutup otomatis, kontrak hampir habis) berjalan sebagai cron di aplikasi dan menulis ke tabel ini.

### `audit_logs`

| Kolom | Tipe | Keterangan |
| --- | --- | --- |
| `actor_id` | `uuid` NULL → users | |
| `view_as_user_id` | `uuid` NULL | Bila aksi dilakukan dalam mode lihat sebagai klien |
| `organization_id` | `uuid` NULL | |
| `action` | `text` | `user.invited`, `user.deactivated`, `user.role_changed`, `auth.login`, `secret.viewed`, `contract.updated`, `org.locked`, ... |
| `target_type`, `target_id` | | |
| `details` | `jsonb` | |
| `ip` | `inet` | |

Hanya ditambah, tidak pernah diubah atau dihapus. Indeks `(organization_id, created_at DESC)` dan `(actor_id, created_at DESC)`.

### `app_settings`

Pasangan `key` (PK) dan `value jsonb`: hari tutup otomatis, batas buka ulang, ukuran file maksimal, chat Telegram internal, kalender bawaan, dan sebagainya.

---

## Aturan isolasi PT

1. Setiap endpoint klien mengambil `organization_id` dari sesi, **tidak pernah** dari parameter request.
2. Query tiket klien selalu memuat `WHERE organization_id = $org`, ditambah untuk Anggota dan Pemantau `AND client_product_id IN (produk yang diakses)`.
3. Query developer selalu dibatasi `internal_access` yang belum dicabut.
4. Lampiran, notifikasi, pencarian, saran duplikat, changelog, dan pengumuman ikut aturan yang sama.
5. Suite test khusus isolasi: dua PT, beberapa peran, setiap endpoint dicoba silang.
6. Opsi lapisan kedua nanti: Row Level Security PostgreSQL dengan `SET app.organization_id` per transaksi.

## Ekstensi PostgreSQL

`citext` (email tanpa beda huruf besar/kecil), `pg_trgm` (saran duplikat), `btree_gist` (kontrak tidak tumpang tindih).
