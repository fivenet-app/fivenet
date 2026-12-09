BEGIN;

ALTER TABLE `fivenet_wiki_pages`
  ADD COLUMN `content_text` LONGTEXT NOT NULL AFTER `content`;

-- Preserve discoverability of existing pages. Future saves use Content.Extract(),
-- which produces the canonical plain-text representation.
UPDATE `fivenet_wiki_pages`
SET `content_text` = CASE
  WHEN JSON_VALID(`content`) THEN TRIM(
    REPLACE(
      REPLACE(
        REPLACE(
          REPLACE(COALESCE(JSON_UNQUOTE(JSON_EXTRACT(`content`, '$**.text')), ''), '[', ' '),
        ']', ' '),
      '"', ' '),
    ',', ' ')
  )
  ELSE TRIM(REGEXP_REPLACE(`content`, '<[^>]*>', ' '))
END;

ALTER TABLE `fivenet_wiki_pages`
  ADD FULLTEXT KEY `idx_fivenet_wiki_pages_content_text` (`content_text`);

COMMIT;
