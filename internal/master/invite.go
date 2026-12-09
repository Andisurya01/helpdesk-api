package master

// Undangan akun (PRD: "Undangan ... berlaku 7 hari. Undangan bisa dikirim ulang atau dibatalkan").
// Membatalkan undangan = menonaktifkan akun; mengaktifkan kembali akun yang belum pernah masuk
// mengirim undangan baru.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"helpdesk-api/internal/auth"
)

// resendGap: jeda minimum antar "Kirim ulang undangan" untuk akun yang sama.
const resendGap = time.Minute

// syncInvitation dipanggil setelah akun diubah: undangan dibatalkan bila akun dinonaktifkan,
// dan dikirim ulang bila akun (masih/kembali) berstatus diundang dan emailnya berganti atau baru diaktifkan.
func syncInvitation(ctx context.Context, tx pgx.Tx, actorID, userID, oldEmail, oldStatus string) error {
	var email, status string
	if err := tx.QueryRow(ctx, `SELECT email::text, status FROM users WHERE id = $1`, userID).Scan(&email, &status); err != nil {
		return err
	}
	switch {
	case status == "inactive":
		return auth.RevokeInvitations(ctx, tx, userID)
	case status == "invited" && (oldStatus == "inactive" || email != oldEmail):
		return auth.Invite(ctx, tx, userID, actorID, 0)
	}
	return nil
}

// ResendInvite mengirim ulang undangan akun yang belum pernah masuk.
// userType "client" atau "internal"; onlyOrg terisi = pemanggil Admin Klien (akun harus milik PT-nya).
func (s PgStore) ResendInvite(ctx context.Context, actorID, onlyOrg, userType, id string) error {
	if !isUUID(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var status string
		var orgID *string
		err := tx.QueryRow(ctx, `
			SELECT status, organization_id FROM users WHERE id = $1 AND user_type = $2 FOR UPDATE`,
			id, userType).Scan(&status, &orgID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && onlyOrg != "" && (orgID == nil || *orgID != onlyOrg)) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "invited" {
			return FieldErrors{"form": "Akun ini sudah aktif atau nonaktif, jadi tidak perlu undangan."}
		}
		if err := auth.Invite(ctx, tx, id, actorID, resendGap); err != nil {
			if errors.Is(err, auth.ErrInviteTooSoon) {
				return FieldErrors{"form": "Undangan baru saja dikirim. Tunggu satu menit sebelum mengirim ulang."}
			}
			return err
		}
		return audit(ctx, tx, actorID, orgID, "user.invite_resend", "user", id, nil)
	})
}
