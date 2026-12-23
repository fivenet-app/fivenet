BEGIN;

ALTER TABLE `fivenet_audit_log` MODIFY COLUMN `meta` varchar(256) DEFAULT NULL;

COMMIT;
