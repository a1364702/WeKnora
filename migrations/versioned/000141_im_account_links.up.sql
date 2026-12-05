CREATE TABLE im_account_pairings (
    tenant_id BIGINT NOT NULL,
    channel_id VARCHAR(36) NOT NULL REFERENCES im_channels(id) ON DELETE CASCADE,
    owner_user_id VARCHAR(36) NOT NULL,
    platform VARCHAR(20) NOT NULL,
    bot_identity VARCHAR(255) NOT NULL CHECK (bot_identity <> ''),
    code_hash VARCHAR(64) NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, channel_id, owner_user_id)
);

CREATE TABLE im_account_links (
    tenant_id BIGINT NOT NULL,
    channel_id VARCHAR(36) NOT NULL REFERENCES im_channels(id) ON DELETE CASCADE,
    platform VARCHAR(20) NOT NULL,
    bot_identity VARCHAR(255) NOT NULL CHECK (bot_identity <> ''),
    sender_id VARCHAR(255) NOT NULL,
    owner_user_id VARCHAR(36) NOT NULL,
    PRIMARY KEY (tenant_id, channel_id, platform, bot_identity, sender_id)
);
CREATE INDEX idx_im_account_links_owner ON im_account_links(tenant_id, channel_id, owner_user_id);

CREATE FUNCTION invalidate_im_account_links_on_bot_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM im_account_pairings WHERE tenant_id = OLD.tenant_id AND channel_id = OLD.id;
    DELETE FROM im_account_links WHERE tenant_id = OLD.tenant_id AND channel_id = OLD.id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER invalidate_im_account_links_on_bot_change
AFTER UPDATE OF tenant_id, platform, bot_identity ON im_channels
FOR EACH ROW WHEN (
    OLD.tenant_id <> NEW.tenant_id OR OLD.platform <> NEW.platform OR OLD.bot_identity <> NEW.bot_identity
)
EXECUTE FUNCTION invalidate_im_account_links_on_bot_change();
