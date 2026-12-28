UPDATE notification.outbox_events SET status='pending' WHERE status='held';
ALTER TABLE notification.outbox_events DROP CONSTRAINT ck_outbox_status,
 ADD CONSTRAINT ck_outbox_status CHECK (status IN ('pending','claimed','published'));
