BEGIN;

ALTER TABLE `fivenet_documents_stamps`
  DROP INDEX `idx_fivenet_documents_stamps_job`,
  DROP COLUMN `job`;

COMMIT;
