package ticket

// Mention @nama di catatan internal (PRD: Percakapan). Klien mengirim daftar user yang di-mention;
// server hanya menerima user internal aktif yang boleh melihat tiket ini dan namanya benar-benar
// tertulis sebagai "@Nama" di catatan, jadi tidak ada mention tersembunyi. Yang di-mention mendapat
// notifikasi "Di-mention" dan otomatis menjadi pengikut tiket (ticket_watchers.source = 'mention').

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// MaxMentions per catatan, supaya satu catatan tidak dipakai membanjiri notifikasi seluruh tim.
const MaxMentions = 10

type MessageInput struct {
	Body     string   `json:"body"`
	Internal bool     `json:"internal"`
	Mentions []string `json:"mentions"`
}

type MentionRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// saveMentions menyimpan mention yang sah dan mengembalikan ID user yang di-mention.
func saveMentions(ctx context.Context, tx pgx.Tx, clientProductID, messageID, actorID, body string, ids []string) ([]string, error) {
	var valid []string
	seen := map[string]bool{}
	for _, id := range ids {
		if isUUID(id) && id != actorID && !seen[id] && len(valid) < MaxMentions {
			seen[id] = true
			valid = append(valid, id)
		}
	}
	if len(valid) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT u.id::text, u.name FROM users u
		WHERE u.id = ANY($1::uuid[]) AND `+eligibleAssignee("$2"), valid, clientProductID)
	if err != nil {
		return nil, err
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[MentionRef])
	if err != nil {
		return nil, err
	}
	lower := strings.ToLower(body)
	var out []string
	for _, p := range people {
		if !strings.Contains(lower, "@"+strings.ToLower(p.Name)) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO message_mentions (message_id, user_id) VALUES ($1, $2)`, messageID, p.ID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO ticket_watchers (ticket_id, user_id, source)
			SELECT ticket_id, $2, 'mention' FROM ticket_messages WHERE id = $1
			ON CONFLICT DO NOTHING`, messageID, p.ID); err != nil {
			return nil, err
		}
		out = append(out, p.ID)
	}
	return out, nil
}

// loadMentions mengisi Message.Mentions (hanya catatan internal; klien tidak pernah menerima catatan internal).
func loadMentions(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, ticketID string, msgs []Message) error {
	idx := map[string]int{}
	for i := range msgs {
		if msgs[i].Visibility == "internal" {
			msgs[i].Mentions = []MentionRef{}
			idx[msgs[i].ID] = i
		}
	}
	if len(idx) == 0 {
		return nil
	}
	rows, err := db.Query(ctx, `
		SELECT mm.message_id::text, u.id::text, u.name
		FROM message_mentions mm
		JOIN ticket_messages m ON m.id = mm.message_id
		JOIN users u ON u.id = mm.user_id
		WHERE m.ticket_id = $1 AND m.visibility = 'internal'
		ORDER BY u.name`, ticketID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var msgID string
		var r MentionRef
		if err := rows.Scan(&msgID, &r.ID, &r.Name); err != nil {
			return err
		}
		if i, ok := idx[msgID]; ok {
			msgs[i].Mentions = append(msgs[i].Mentions, r)
		}
	}
	return rows.Err()
}
