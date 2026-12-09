ALTER TABLE desktop_devices ADD COLUMN execution_kind VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE desktop_devices ADD COLUMN execution_poll_at TIMESTAMPTZ;

CREATE TABLE desktop_turns (
    id VARCHAR(36) PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    session_id VARCHAR(36) NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    device_id VARCHAR(36) NOT NULL REFERENCES desktop_devices(id) ON DELETE CASCADE,
    device_digest VARCHAR(64) NOT NULL,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('local', 'cloud')),
    status VARCHAR(16) NOT NULL CHECK (status IN ('pending', 'running', 'finished', 'acknowledged', 'unclaimed', 'cancelled')),
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    job TEXT,
    last_sequence INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX idx_desktop_turns_pending ON desktop_turns (device_id, created_at, id) WHERE status = 'pending';
CREATE INDEX idx_desktop_turns_active ON desktop_turns (device_id, status, expires_at) WHERE status IN ('pending', 'running', 'finished');

CREATE TABLE desktop_turn_events (
    turn_id VARCHAR(36) NOT NULL REFERENCES desktop_turns(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL,
    digest VARCHAR(64) NOT NULL,
    payload TEXT,
    PRIMARY KEY (turn_id, sequence)
);
