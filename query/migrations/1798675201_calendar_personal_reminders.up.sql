BEGIN;

CREATE TABLE `fivenet_user_calendar_reminder_settings` (
  `user_id` int(11) NOT NULL,
  `reminder_times` longtext NOT NULL,
  `created_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`user_id`),
  CONSTRAINT `fk_calendar_reminder_settings_user` FOREIGN KEY (`user_id`) REFERENCES `fivenet_user` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB;

CREATE TABLE `fivenet_calendar_personal_reminder_sends` (
  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  `user_id` int(11) NOT NULL,
  `entry_id` bigint(20) unsigned NOT NULL,
  `occurrence_key` varchar(128) NOT NULL,
  `offset_seconds` int NOT NULL,
  `created_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_personal_reminder_unique` (`user_id`, `entry_id`, `occurrence_key`, `offset_seconds`),
  KEY `idx_personal_reminder_entry` (`entry_id`),
  KEY `idx_personal_reminder_created` (`created_at`),
  CONSTRAINT `fk_personal_reminder_user` FOREIGN KEY (`user_id`) REFERENCES `fivenet_user` (`id`) ON DELETE CASCADE ON UPDATE CASCADE,
  CONSTRAINT `fk_personal_reminder_entry` FOREIGN KEY (`entry_id`) REFERENCES `fivenet_calendar_entries` (`id`) ON DELETE CASCADE ON UPDATE CASCADE
) ENGINE=InnoDB;

COMMIT;
