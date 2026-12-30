BEGIN;
DELETE FROM fivenet_rbac_permissions WHERE namespace = 'settings' AND service = 'SettingsService' AND name IN ('GetJobDiscordSettings', 'SetJobDiscordSettings');
COMMIT;
