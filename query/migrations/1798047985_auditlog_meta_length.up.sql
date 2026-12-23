BEGIN;

ALTER TABLE `fivenet_audit_log` MODIFY COLUMN `meta` varchar(384) DEFAULT NULL;

COMMIT;
