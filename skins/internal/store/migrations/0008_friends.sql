-- 0008_friends.sql — the friends list, added to §3 after the fact.
--
-- One row is one player who asked to see another: user_id follows friend_id,
-- and a friendship is mutual when both rows exist. The pair is the primary key,
-- so asking twice is the same row rather than two, and both foreign keys take a
-- removed player's rows with them. Neither column is a name: a display name is
-- not an identity, so only users.id is stored.
--
-- Nothing else changes: no table of §3 is edited, retyped or dropped, and this
-- migration only adds a table of its own.

CREATE TABLE IF NOT EXISTS friends (
  user_id    BIGINT UNSIGNED NOT NULL,
  friend_id  BIGINT UNSIGNED NOT NULL,
  created_at TIMESTAMP       NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (user_id, friend_id),
  KEY idx_friends_friend (friend_id),
  CONSTRAINT fk_friends_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT fk_friends_friend FOREIGN KEY (friend_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE=InnoDB;
