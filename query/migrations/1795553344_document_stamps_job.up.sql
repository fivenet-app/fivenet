BEGIN;

-- A stamp belongs to the job that created it. Historically `name` was used
-- as a surrogate owner, which made the per-job limit depend on a
-- user-editable label. Authorization remains in the stamp ACL.
ALTER TABLE `fivenet_documents_stamps`
  ADD COLUMN `job` varchar(20) NOT NULL DEFAULT '' AFTER `name`,
  ADD KEY `idx_fivenet_documents_stamps_job` (`job`);

-- Preserve the legacy ownership convention for existing rows. New rows use
-- the authenticated user's job and no longer depend on their display name.
UPDATE `fivenet_documents_stamps`
SET `job` = `name`
WHERE `job` = '';

COMMIT;
