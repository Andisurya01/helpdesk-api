-- +goose Up
-- Fase 2 tahap 9: setiap notifikasi di aplikasi juga dikirim lewat web push (bila user berlangganan)
-- dan Telegram (khusus internal, untuk kejadian penting). Trigger mencakup semua jalur notifikasi.

-- +goose StatementBegin
CREATE FUNCTION notifications_fanout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM push_subscriptions WHERE user_id = NEW.user_id) THEN
        INSERT INTO jobs (kind, payload, max_attempts) VALUES ('push.send', jsonb_build_object('notificationId', NEW.id), 3);
    END IF;
    -- Telegram: tiket baru Darurat, di-assign, di-mention, peringatan SLA.
    IF NEW.event_type IN ('ticket_created', 'assigned', 'mention', 'sla_warning')
       AND EXISTS (SELECT 1 FROM users WHERE id = NEW.user_id AND user_type = 'internal' AND telegram_chat_id IS NOT NULL)
       AND (NEW.event_type <> 'ticket_created'
            OR EXISTS (SELECT 1 FROM tickets WHERE id = NEW.ticket_id AND priority = 'urgent')) THEN
        INSERT INTO jobs (kind, payload, max_attempts) VALUES ('telegram.send', jsonb_build_object('notificationId', NEW.id), 3);
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER notifications_fanout AFTER INSERT ON notifications
    FOR EACH ROW WHEN (NEW.in_app) EXECUTE FUNCTION notifications_fanout();

-- +goose Down
DROP TRIGGER notifications_fanout ON notifications;
DROP FUNCTION notifications_fanout();
