-- Notifikasi: saluran per baris (in_app = tampil di lonceng; email_pending = email belum dikirim,
-- digabung per tiket per 5 menit) dan siaran real-time lewat LISTEN/NOTIFY setelah commit.

-- +goose Up
ALTER TABLE notifications ADD COLUMN in_app boolean NOT NULL DEFAULT true;
ALTER TABLE notifications ADD COLUMN email_pending boolean NOT NULL DEFAULT false;
CREATE INDEX notifications_email_pending_idx ON notifications (user_id, ticket_id) WHERE email_pending;

-- +goose StatementBegin
CREATE FUNCTION notifications_broadcast() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('notifications', NEW.user_id::text);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER notifications_broadcast AFTER INSERT ON notifications
    FOR EACH ROW WHEN (NEW.in_app) EXECUTE FUNCTION notifications_broadcast();

-- +goose Down
DROP TRIGGER notifications_broadcast ON notifications;
DROP FUNCTION notifications_broadcast();
DROP INDEX notifications_email_pending_idx;
ALTER TABLE notifications DROP COLUMN email_pending;
ALTER TABLE notifications DROP COLUMN in_app;
