BEGIN;
RENAME TABLE `fivenet_discord_notification_settings` TO `fivenet_account_notification_settings`;
ALTER TABLE `fivenet_account_notification_settings`
  CHANGE COLUMN `enabled` `discord_opt_in` tinyint(1) NOT NULL DEFAULT 0,
  CHANGE COLUMN `dnd` `discord_dnd` tinyint(1) NOT NULL DEFAULT 0,
  ADD COLUMN `browser_dnd` tinyint(1) NOT NULL DEFAULT 0,
  ADD COLUMN `revision` bigint(20) unsigned NOT NULL DEFAULT 0;
COMMIT;
