BEGIN;

ALTER TABLE `fivenet_wiki_pages`
  DROP INDEX `idx_fivenet_wiki_pages_content_text`,
  DROP COLUMN `content_text`;

COMMIT;
