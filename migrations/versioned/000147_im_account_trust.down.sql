DROP TRIGGER IF EXISTS revoke_im_account_access_on_feishu_origin_change ON im_channels;
DROP TRIGGER IF EXISTS revoke_im_account_access_on_user_disable ON users;
DROP FUNCTION IF EXISTS revoke_im_account_access_on_user_disable();
