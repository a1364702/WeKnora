DROP TRIGGER IF EXISTS invalidate_im_account_links_on_bot_change ON im_channels;
DROP FUNCTION IF EXISTS invalidate_im_account_links_on_bot_change();
DROP TABLE IF EXISTS im_account_links;
DROP TABLE IF EXISTS im_account_pairings;
