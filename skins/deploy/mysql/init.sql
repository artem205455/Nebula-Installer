-- The local development database of skins/docker-compose.yml.
--
-- The database itself is created by the operator on a real deployment; this
-- file only does it for a local container, so a fresh machine has the
-- contract's database and user without a manual step. The tables are created
-- by the service's migrations (skins/internal/store/migrations), not here.
--
-- The password below is local only: it is the one in skins/skins.env.example.

CREATE DATABASE IF NOT EXISTS nebula_skins
  CHARACTER SET utf8mb4
  COLLATE utf8mb4_0900_ai_ci;

CREATE USER IF NOT EXISTS 'nebula'@'%' IDENTIFIED BY 'change-me';
GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX, REFERENCES
  ON nebula_skins.* TO 'nebula'@'%';
FLUSH PRIVILEGES;
