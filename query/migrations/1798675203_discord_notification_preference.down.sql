BEGIN;
ALTER TABLE `fivenet_user_notification_preferences`
  DROP COLUMN `discord_enabled`;
COMMIT;
