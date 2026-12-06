CREATE FUNCTION revoke_im_account_access_on_user_disable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM im_account_pairings WHERE owner_user_id = NEW.id;
    DELETE FROM im_account_links WHERE owner_user_id = NEW.id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER revoke_im_account_access_on_user_disable
AFTER UPDATE OF is_active, deleted_at ON users
FOR EACH ROW WHEN (NOT NEW.is_active OR NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION revoke_im_account_access_on_user_disable();

CREATE TRIGGER revoke_im_account_access_on_feishu_origin_change
AFTER UPDATE OF credentials ON im_channels
FOR EACH ROW WHEN (
    OLD.platform = 'feishu' AND (
        rtrim(trim(COALESCE(OLD.credentials ->> 'api_base_url', '')), '/') NOT IN ('', 'https://open.feishu.cn') OR
        rtrim(trim(COALESCE(NEW.credentials ->> 'api_base_url', '')), '/') NOT IN ('', 'https://open.feishu.cn')
    )
)
EXECUTE FUNCTION invalidate_im_account_links_on_bot_change();

DELETE FROM im_account_pairings AS a WHERE
    NOT EXISTS (SELECT 1 FROM users u WHERE u.id = a.owner_user_id AND u.is_active AND u.deleted_at IS NULL)
    OR EXISTS (SELECT 1 FROM im_channels c WHERE c.id = a.channel_id AND c.platform = 'feishu'
        AND rtrim(trim(COALESCE(c.credentials ->> 'api_base_url', '')), '/') NOT IN ('', 'https://open.feishu.cn'));

DELETE FROM im_account_links AS a WHERE
    NOT EXISTS (SELECT 1 FROM users u WHERE u.id = a.owner_user_id AND u.is_active AND u.deleted_at IS NULL)
    OR EXISTS (SELECT 1 FROM im_channels c WHERE c.id = a.channel_id AND c.platform = 'feishu'
        AND rtrim(trim(COALESCE(c.credentials ->> 'api_base_url', '')), '/') NOT IN ('', 'https://open.feishu.cn'));
