BEGIN;
ALTER TABLE `fivenet_user_notification_preferences`
  ADD COLUMN `discord_enabled` tinyint(1) DEFAULT NULL AFTER `sound_enabled`;
COMMIT;
