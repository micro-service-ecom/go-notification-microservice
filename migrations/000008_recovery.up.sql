ALTER TABLE notification.deliveries ADD COLUMN replay_limit integer CHECK (replay_limit > 0);
ALTER TABLE notification.outbox_events
    ADD COLUMN recovery_count integer NOT NULL DEFAULT 0 CHECK (recovery_count >= 0),
    ADD COLUMN recovered_at timestamptz;
-- Existing indexes cover published_at and expired delivery leases.
CREATE INDEX idx_recovery_channels ON notification.deliveries(current_event_id, updated_at)
    WHERE status IN ('pending','retry_wait','in_progress');

GRANT USAGE ON SCHEMA notification TO notification_operator;
GRANT SELECT ON notification.replay_audit, notification.quarantine TO notification_operator;
CREATE VIEW notification.replay_candidates AS
SELECT d.id, d.channel, d.status, d.attempt_count, d.current_event_id, d.last_error_code,
       e.status AS publication, r.accepted_at, a.started_at AS first_attempt
FROM notification.deliveries d
JOIN notification.outbox_events e ON e.event_id=d.current_event_id
JOIN notification.receipts r ON r.notification_id=d.notification_id
LEFT JOIN notification.delivery_attempts a ON a.delivery_id=d.id AND a.attempt_no=1;
GRANT SELECT ON notification.replay_candidates TO notification_operator;

-- All writes use the authenticated login. Direct table writes are not granted.
CREATE FUNCTION notification.replay(target uuid, previous uuid, action uuid, explanation text,
    extra integer, max_age interval, key_window interval)
RETURNS uuid LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE
    d notification.deliveries;
    e notification.outbox_events;
    audit notification.replay_audit;
    replacement uuid := gen_random_uuid();
    due timestamptz;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended(action::text,0));
    SELECT * INTO audit FROM notification.replay_audit WHERE action_id=action;
    IF FOUND THEN
        IF (audit.operator_id,audit.delivery_id,audit.old_event_id,audit.reason)
            IS DISTINCT FROM (session_user::text,target,previous,explanation) THEN
            RAISE EXCEPTION 'Action conflict';
        END IF;
        RETURN audit.new_event_id;
    END IF;
    SELECT * INTO STRICT e FROM notification.outbox_events WHERE event_id=previous FOR UPDATE;
    SELECT * INTO STRICT d FROM notification.deliveries WHERE id=target AND current_event_id=previous FOR UPDATE;
    due := clock_timestamp();
    IF NOT (d.status IN ('held','exhausted') OR
        (d.status IN ('pending','retry_wait') AND e.status='held' AND e.resolved_at IS NULL))
        OR extra NOT BETWEEN 1 AND 1000 OR max_age IS NULL OR key_window IS NULL
        OR NOT EXISTS (SELECT FROM notification.receipts WHERE notification_id=d.notification_id
            AND accepted_at+max_age>due)
        OR (d.channel='push' AND d.attempt_count>0 AND NOT EXISTS (
            SELECT FROM notification.delivery_attempts WHERE delivery_id=target AND attempt_no=1
            AND started_at+least(key_window,interval '696 hours')>due)) THEN
        RAISE EXCEPTION 'Ineligible replay';
    END IF;
    INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,available_at)
        VALUES(replacement,d.notification_id,target,due);
    INSERT INTO notification.replay_audit(action_id,operator_id,reason,delivery_id,old_event_id,new_event_id,additional_attempts)
        VALUES(action,session_user,explanation,target,previous,replacement,extra);
    UPDATE notification.deliveries SET status='retry_wait', current_event_id=replacement,
        next_attempt_at=due, replay_limit=attempt_count+extra, updated_at=due WHERE id=target;
    UPDATE notification.outbox_events SET resolved_at=due WHERE event_id=previous AND resolved_at IS NULL
        AND NOT EXISTS (SELECT FROM notification.deliveries WHERE current_event_id=previous
            AND status IN ('pending','retry_wait','in_progress'));
    RETURN replacement;
END $$;
REVOKE ALL ON FUNCTION notification.replay FROM PUBLIC;
GRANT EXECUTE ON FUNCTION notification.replay TO notification_operator;

CREATE FUNCTION notification.review_quarantine(digest text, explanation text, remove_record boolean)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
    IF remove_record THEN
        DELETE FROM notification.quarantine WHERE dedup_key=digest AND resolved_at IS NOT NULL;
    ELSIF length(btrim(explanation))>0 THEN
        UPDATE notification.quarantine SET resolved_at=clock_timestamp(),
            resolution=session_user || ': ' || explanation WHERE dedup_key=digest AND resolved_at IS NULL;
    ELSE
        RAISE EXCEPTION 'Reason required';
    END IF;
    IF NOT FOUND THEN RAISE EXCEPTION 'Missing or incompatible quarantine state'; END IF;
END $$;
REVOKE ALL ON FUNCTION notification.review_quarantine FROM PUBLIC;
GRANT EXECUTE ON FUNCTION notification.review_quarantine TO notification_operator;
