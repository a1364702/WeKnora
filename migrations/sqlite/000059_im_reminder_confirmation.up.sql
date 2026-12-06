ALTER TABLE im_push_outbox ADD COLUMN reminder_confirmed_at DATETIME;
CREATE INDEX idx_im_push_unconfirmed_due ON im_push_outbox (due_at, id) WHERE reminder_confirmed_at IS NULL;
