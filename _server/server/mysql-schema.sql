-- Permanent accounts are inserted only after a valid email confirmation.
CREATE TABLE IF NOT EXISTS nebula_users (
  id VARCHAR(64) NOT NULL PRIMARY KEY,
  nick VARCHAR(16) NOT NULL,
  email VARCHAR(254) NOT NULL,
  password_hash VARCHAR(255) NOT NULL,
  verified BOOLEAN NOT NULL DEFAULT FALSE,
  verify_hash CHAR(64) NULL,
  verify_expires DATETIME(6) NULL,
  created_at DATETIME(6) NOT NULL,
  UNIQUE KEY uq_nebula_users_nick (nick),
  UNIQUE KEY uq_nebula_users_email (email),
  UNIQUE KEY uq_nebula_users_verify (verify_hash)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Temporary registration requests expire after five minutes.
CREATE TABLE IF NOT EXISTS nebula_pending_registrations (
  id VARCHAR(64) NOT NULL PRIMARY KEY,
  nick VARCHAR(16) NOT NULL,
  email VARCHAR(254) NOT NULL,
  password_hash VARCHAR(255) NOT NULL,
  verify_hash CHAR(64) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  UNIQUE KEY uq_nebula_pending_nick (nick),
  UNIQUE KEY uq_nebula_pending_email (email),
  UNIQUE KEY uq_nebula_pending_verify (verify_hash),
  KEY ix_nebula_pending_expiry (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS nebula_sessions (
  token_hash CHAR(64) NOT NULL PRIMARY KEY,
  user_id VARCHAR(64) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  KEY ix_nebula_sessions_user (user_id),
  KEY ix_nebula_sessions_expiry (expires_at),
  CONSTRAINT fk_nebula_sessions_user FOREIGN KEY (user_id) REFERENCES nebula_users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
