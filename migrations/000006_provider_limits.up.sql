CREATE TABLE notification.provider_limits (
    channel text CONSTRAINT pk_provider_limits PRIMARY KEY,
    next_allowed timestamptz NOT NULL DEFAULT now(),
    next_slot timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_provider_channel CHECK (channel IN ('email','push'))
);
INSERT INTO notification.provider_limits (channel) VALUES ('push'), ('email');
GRANT SELECT, UPDATE (next_allowed, next_slot) ON notification.provider_limits TO notification_runtime;
