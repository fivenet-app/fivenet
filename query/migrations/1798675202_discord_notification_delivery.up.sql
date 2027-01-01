BEGIN;
CREATE TABLE `fivenet_discord_notification_settings` (
  `account_id` bigint(20) unsigned NOT NULL,
  `enabled` tinyint(1) NOT NULL DEFAULT 0,
  `dnd` tinyint(1) NOT NULL DEFAULT 0,
  `updated_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`account_id`),
  CONSTRAINT `fk_discord_notification_settings_account` FOREIGN KEY (`account_id`) REFERENCES `fivenet_accounts` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB;
CREATE TABLE `fivenet_discord_notification_outbox` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `account_id` bigint(20) unsigned NOT NULL,
  `user_id` int(11) NOT NULL,
  `discord_user_id` varchar(32) NOT NULL,
  `category` smallint NOT NULL,
  `kind` smallint NOT NULL,
  `entity_id` bigint(20) DEFAULT NULL,
  `occurrence_key` varchar(128) DEFAULT NULL,
  `created_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `expires_at` datetime(3) NOT NULL,
  `event_start` datetime(3) DEFAULT NULL,
  `next_attempt_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `lease_until` datetime(3) DEFAULT NULL,
  `lease_token` varchar(64) DEFAULT NULL,
  `attempts` int NOT NULL DEFAULT 0,
  `state` varchar(16) NOT NULL DEFAULT 'pending',
  `last_error` varchar(255) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_discord_outbox_pending` (`state`,`next_attempt_at`,`lease_until`,`id`),
  KEY `idx_discord_outbox_account` (`account_id`),
  KEY `idx_discord_outbox_user` (`user_id`),
  CONSTRAINT `fk_discord_outbox_account` FOREIGN KEY (`account_id`) REFERENCES `fivenet_accounts` (`id`) ON DELETE CASCADE ON UPDATE CASCADE,
  CONSTRAINT `fk_discord_outbox_user` FOREIGN KEY (`user_id`) REFERENCES `fivenet_user` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB;
COMMIT;
