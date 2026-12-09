DROP TABLE desktop_turn_events;
DROP TABLE desktop_turns;
ALTER TABLE desktop_devices DROP COLUMN execution_poll_at;
ALTER TABLE desktop_devices DROP COLUMN execution_kind;
