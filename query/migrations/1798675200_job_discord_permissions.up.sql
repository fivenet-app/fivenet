BEGIN;

INSERT IGNORE INTO fivenet_rbac_permissions (namespace, service, name, guard_name, `order`)
SELECT namespace, service, 'GetJobDiscordSettings', 'settings-settingsservice-getjobdiscordsettings', `order`
FROM fivenet_rbac_permissions WHERE namespace = 'settings' AND service = 'SettingsService' AND name = 'GetJobProps';
INSERT IGNORE INTO fivenet_rbac_permissions (namespace, service, name, guard_name, `order`)
SELECT namespace, service, 'SetJobDiscordSettings', 'settings-settingsservice-setjobdiscordsettings', `order`
FROM fivenet_rbac_permissions WHERE namespace = 'settings' AND service = 'SettingsService' AND name = 'SetJobProps';

INSERT IGNORE INTO fivenet_rbac_roles_permissions (role_id, permission_id, val)
SELECT rp.role_id, newp.id, rp.val FROM fivenet_rbac_roles_permissions rp
JOIN fivenet_rbac_permissions oldp ON oldp.id = rp.permission_id
JOIN fivenet_rbac_permissions newp ON newp.namespace = oldp.namespace AND newp.service = oldp.service
  AND newp.name = CASE oldp.name WHEN 'GetJobProps' THEN 'GetJobDiscordSettings' WHEN 'SetJobProps' THEN 'SetJobDiscordSettings' END
WHERE oldp.namespace = 'settings' AND oldp.service = 'SettingsService' AND oldp.name IN ('GetJobProps', 'SetJobProps');

INSERT IGNORE INTO fivenet_rbac_job_permissions (job, permission_id, val)
SELECT jp.job, newp.id, jp.val FROM fivenet_rbac_job_permissions jp
JOIN fivenet_rbac_permissions oldp ON oldp.id = jp.permission_id
JOIN fivenet_rbac_permissions newp ON newp.namespace = oldp.namespace AND newp.service = oldp.service
  AND newp.name = CASE oldp.name WHEN 'GetJobProps' THEN 'GetJobDiscordSettings' WHEN 'SetJobProps' THEN 'SetJobDiscordSettings' END
WHERE oldp.namespace = 'settings' AND oldp.service = 'SettingsService' AND oldp.name IN ('GetJobProps', 'SetJobProps');

COMMIT;
