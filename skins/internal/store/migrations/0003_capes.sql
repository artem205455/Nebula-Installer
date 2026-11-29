-- 0003_capes.sql — the cape catalog of docs/CONTRACT-SKINS.md §3 and §4.
--
-- A cape is a catalog entry, not a file one user owns: the owner publishes it
-- once, and every Nebula account may choose it. The PNG itself is a file named
-- by its digest, exactly as a skin is, so no image bytes live in this schema.
--
-- users.cape_id is the chosen cape and has no foreign key, for the same reason
-- users.current_skin_id has none: capes is created after users, and a pointer
-- the other way would make the first catalog insert circular. A cape that is
-- removed is cleared from every user in the same transaction
-- (store.DeleteCape), so a dangling choice is not left behind.
--
-- kind is the two entries §4 names: 'vanilla' for a cape that looks like a
-- Minecraft one, 'nebula' for an exclusive design. available is what the owner
-- switches off to take an entry out of the catalog without deleting it.

ALTER TABLE users ADD COLUMN cape_id BIGINT UNSIGNED NULL;

CREATE TABLE IF NOT EXISTS capes (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  slug       VARCHAR(48)  NOT NULL,
  name       VARCHAR(48)  NOT NULL,
  kind       ENUM('vanilla','nebula') NOT NULL,
  sha256     BINARY(32)   NOT NULL,
  bytes      INT UNSIGNED NOT NULL,
  width      SMALLINT UNSIGNED NOT NULL,
  height     SMALLINT UNSIGNED NOT NULL,
  available  BOOLEAN      NOT NULL DEFAULT TRUE,
  created_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uq_capes_slug (slug),
  KEY idx_capes_catalog (available, kind)
) ENGINE=InnoDB;
