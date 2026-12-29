DROP FUNCTION notification.review_quarantine;
DROP FUNCTION notification.replay;
DROP VIEW notification.replay_candidates;
REVOKE SELECT ON notification.replay_audit, notification.quarantine FROM notification_operator;
REVOKE USAGE ON SCHEMA notification FROM notification_operator;
DROP INDEX notification.idx_recovery_channels;
ALTER TABLE notification.outbox_events DROP COLUMN recovery_count, DROP COLUMN recovered_at;
ALTER TABLE notification.deliveries DROP COLUMN replay_limit;
