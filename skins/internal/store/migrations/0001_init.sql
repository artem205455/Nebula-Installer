-- 0001_init.sql — the tables of docs/CONTRACT-SKINS.md §3.
--
-- One statement per block: a statement ends with a semicolon at the end of a
-- line, comment lines start with --, and internal/store/migrate.go splits the
-- file that way. The database itself is created by the operator (or by
-- deploy/mysql/init.sql in a local container); this file creates the tables
-- and nothing else.
--
-- users.nebula_uuid is the identity. users.minecraft_uuid is a link, used only
-- by /v1/lookup/minecraft/..., and it is nullable because a guest has none.
-- users.current_skin_id has no foreign key on purpose: skins.owner_id already
-- points at users, and a second pointer the other way would make the first
-- skin insert circular. No image bytes live in this schema: skins.sha256 names
-- a file on disk.

CREATE TABLE IF NOT EXISTS users (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  nebula_uuid     BINARY(16)      NOT NULL,
  display_name    VARCHAR(16)     NOT NULL,
  account_type    ENUM('microsoft','guest') NOT NULL,
  minecraft_uuid  BINARY(16)      NULL,
  current_skin_id BIGINT UNSIGNED NULL,
  created_at      TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at      TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uq_users_nebula (nebula_uuid),
  UNIQUE KEY uq_users_minecraft (minecraft_uuid),
  KEY idx_users_name (display_name)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS skins (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  owner_id   BIGINT UNSIGNED NOT NULL,
  sha256     BINARY(32)      NOT NULL,
  bytes      INT UNSIGNED    NOT NULL,
  width      SMALLINT UNSIGNED NOT NULL,
  height     SMALLINT UNSIGNED NOT NULL,
  model      ENUM('classic','slim') NOT NULL,
  created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uq_skins_owner_sha (owner_id, sha256),
  KEY idx_skins_owner (owner_id, created_at),
  CONSTRAINT fk_skins_owner FOREIGN KEY (owner_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS skin_history (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  user_id    BIGINT UNSIGNED NOT NULL,
  skin_id    BIGINT UNSIGNED NOT NULL,
  changed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_history_user (user_id, changed_at),
  CONSTRAINT fk_history_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT fk_history_skin FOREIGN KEY (skin_id) REFERENCES skins (id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS link_codes (
  state_hash     BINARY(32)      NOT NULL,
  minecraft_uuid BINARY(16)      NOT NULL,
  display_name   VARCHAR(16)     NOT NULL,
  return_url     VARCHAR(255)    NOT NULL,
  created_at     TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
  expires_at     TIMESTAMP       NOT NULL,
  confirmed_by   BIGINT UNSIGNED NULL,
  consumed_at    TIMESTAMP       NULL,
  PRIMARY KEY (state_hash),
  KEY idx_link_expiry (expires_at)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS tokens (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  user_id      BIGINT UNSIGNED NOT NULL,
  token_hash   BINARY(32)      NOT NULL,
  kind         ENUM('access','refresh','site') NOT NULL,
  family       BINARY(16)      NOT NULL,
  scope        VARCHAR(64)     NOT NULL,
  created_at   TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
  expires_at   TIMESTAMP       NOT NULL,
  last_used_at TIMESTAMP       NULL,
  revoked_at   TIMESTAMP       NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_tokens_hash (token_hash),
  KEY idx_tokens_user (user_id, kind),
  CONSTRAINT fk_tokens_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS oauth_states (
  state_hash BINARY(32)   NOT NULL,
  return_url VARCHAR(255) NOT NULL,
  created_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
  used_at    TIMESTAMP    NULL,
  PRIMARY KEY (state_hash)
) ENGINE=InnoDB;
