package master

// Pengaturan aturan otomatis (PRD: Aturan otomatis — "Angka-angka ini bisa diubah Super Admin di pengaturan").

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
)

// AutoSettings: nilai app_settings yang boleh diubah dari halaman Pengaturan.
type AutoSettings struct {
	NeedInfoReminderDays int  `json:"needInfoReminderDays"`
	NeedInfoCloseDays    int  `json:"needInfoCloseDays"`
	UATCloseDays         int  `json:"uatCloseDays"`
	ReopenWindowDays     int  `json:"reopenWindowDays"`
	OutOfHoursReply      bool `json:"outOfHoursReply"`
	EmailBatchMinutes    int  `json:"emailBatchMinutes"`
}

var settingKeys = map[string]string{
	"needInfoReminderDays": "auto.need_info_reminder_days",
	"needInfoCloseDays":    "auto.need_info_close_days",
	"uatCloseDays":         "auto.uat_close_days",
	"reopenWindowDays":     "auto.reopen_window_days",
	"outOfHoursReply":      "auto.out_of_hours_reply",
	"emailBatchMinutes":    "notify.email_batch_minutes",
}

func defaultAutoSettings() AutoSettings {
	return AutoSettings{NeedInfoReminderDays: 2, NeedInfoCloseDays: 7, UATCloseDays: 5, ReopenWindowDays: 14, OutOfHoursReply: true, EmailBatchMinutes: 5}
}

func (in AutoSettings) Validate() error {
	e := FieldErrors{}
	check := func(key string, v, lo, hi int) {
		if v < lo || v > hi {
			e[key] = "Isi angka " + strconv.Itoa(lo) + "–" + strconv.Itoa(hi)
		}
	}
	check("needInfoReminderDays", in.NeedInfoReminderDays, 0, 30)
	check("needInfoCloseDays", in.NeedInfoCloseDays, 0, 90)
	check("uatCloseDays", in.UATCloseDays, 0, 90)
	check("reopenWindowDays", in.ReopenWindowDays, 0, 365)
	check("emailBatchMinutes", in.EmailBatchMinutes, 0, 60)
	if in.NeedInfoCloseDays > 0 && in.NeedInfoReminderDays >= in.NeedInfoCloseDays && e["needInfoReminderDays"] == "" {
		e["needInfoReminderDays"] = "Pengingat harus sebelum tutup otomatis"
	}
	return e.orNil()
}

func (s PgStore) GetAutoSettings(ctx context.Context) (AutoSettings, error) {
	out := defaultAutoSettings()
	rows, err := s.DB.Query(ctx, `SELECT key, value FROM app_settings WHERE key = ANY($1)`, settingValues())
	if err != nil {
		return out, err
	}
	m := map[string]json.RawMessage{}
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return out, err
		}
		m[k] = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	// Bentuk JSON sama dengan AutoSettings; gabungkan per kolom.
	obj := map[string]json.RawMessage{}
	for field, key := range settingKeys {
		if v, ok := m[key]; ok {
			obj[field] = v
		}
	}
	b, _ := json.Marshal(obj)
	_ = json.Unmarshal(b, &out)
	return out, nil
}

func settingValues() []string {
	out := make([]string, 0, len(settingKeys))
	for _, k := range settingKeys {
		out = append(out, k)
	}
	return out
}

func (s PgStore) UpdateAutoSettings(ctx context.Context, actorID string, in AutoSettings) error {
	if err := in.Validate(); err != nil {
		return err
	}
	raw, _ := json.Marshal(in)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		for field, key := range settingKeys {
			if _, err := tx.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2, now())
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, []byte(fields[field])); err != nil {
				return err
			}
		}
		// target_id bertipe uuid; pengaturan global tidak punya id, jadi dipakai uuid nol.
		return audit(ctx, tx, actorID, nil, "settings.update", "app_settings", "00000000-0000-0000-0000-000000000000", map[string]any{"values": in})
	})
}

type SettingsStore interface {
	GetAutoSettings(ctx context.Context) (AutoSettings, error)
	UpdateAutoSettings(ctx context.Context, actorID string, in AutoSettings) error
}

func (h *Handler) getAutoSettings(c *fiber.Ctx) error {
	v, err := h.Settings.GetAutoSettings(c.UserContext())
	if err != nil {
		return err
	}
	return noStore(c).JSON(v)
}

func (h *Handler) updateAutoSettings(c *fiber.Ctx) error {
	in, err := body[AutoSettings](c)
	if err != nil {
		return err
	}
	return done(c, h.Settings.UpdateAutoSettings(c.UserContext(), h.actorID(c), in))
}
