-- 0005_licences.sql — the licence the product no longer has.
--
-- The product is free, so this table is history: the migration is kept as it was
-- applied, and 0007_drop_licences.sql removes it again. Nothing reads it.
--
-- A licence belongs to one Nebula account and carries a number of seats: it is
-- granted by an operator (an INSERT, or whatever the panel does later), never
-- by a client. A device is one activation of one seat: the hash of the
-- identifier the launcher generated, so no identifier and no secret is stored
-- here in the clear.
--
-- A device is revoked, never deleted: the row is what a support question is
-- answered from. A licence that is revoked refuses every activation and every
-- ticket, and the devices stay as they were.

CREATE TABLE IF NOT EXISTS licences (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  user_id    BIGINT UNSIGNED NOT NULL,
  status     ENUM('active','revoked') NOT NULL DEFAULT 'active',
  seats      INT UNSIGNED NOT NULL DEFAULT 1,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uq_licences_user (user_id),
  CONSTRAINT fk_licences_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS licence_devices (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  licence_id   BIGINT UNSIGNED NOT NULL,
  device_hash  BINARY(32)      NOT NULL,
  name         VARCHAR(64)     NOT NULL,
  activated_at TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
  last_seen_at TIMESTAMP       NULL,
  revoked_at   TIMESTAMP       NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_devices_hash (licence_id, device_hash),
  KEY idx_devices_active (licence_id, revoked_at),
  CONSTRAINT fk_devices_licence FOREIGN KEY (licence_id) REFERENCES licences (id) ON DELETE CASCADE
) ENGINE=InnoDB;
