DELETE FROM im_push_outbox WHERE reminder_confirmed_at IS NOT NULL;
DROP INDEX idx_im_push_unconfirmed_due;
ALTER TABLE im_push_outbox DROP COLUMN reminder_confirmed_at;
