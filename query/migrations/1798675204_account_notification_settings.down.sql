BEGIN;
ALTER TABLE `fivenet_account_notification_settings`
  CHANGE COLUMN `discord_opt_in` `enabled` tinyint(1) NOT NULL DEFAULT 0,
  CHANGE COLUMN `discord_dnd` `dnd` tinyint(1) NOT NULL DEFAULT 0,
  DROP COLUMN `browser_dnd`,
  DROP COLUMN `revision`;
RENAME TABLE `fivenet_account_notification_settings` TO `fivenet_discord_notification_settings`;
COMMIT;
