-- 0006_named_accounts.sql — a Nebula Account that a player registers in the
-- launcher, and the official cosmetics a Microsoft account shows to the others.
--
-- password_hash is the PBKDF2 value of internal/secret: `NULL` for a Microsoft
-- account, which has no password here, and a value for a Nebula Account.
--
-- display_name is unique inside one identity and not across them: a Nebula
-- Account may play under the same name as a Microsoft account, because they are
-- two players with two sources of cosmetics. The Nebula login is the name and
-- the password, so it is unique among Nebula Accounts, and a database that
-- already holds two of them with one name refuses this migration instead of
-- renaming a player.
--
-- official_skin and official_cape are the addresses of the Mojang skin and
-- cape of a Microsoft account, written when its owner signs in through the
-- launcher: a Nebula player in the same game shows them to everyone, and a
-- Microsoft account has none of this service's cosmetics.

ALTER TABLE users ADD COLUMN password_hash VARCHAR(160) NULL;

ALTER TABLE users ADD COLUMN official_skin VARCHAR(255) NULL;

ALTER TABLE users ADD COLUMN official_cape VARCHAR(255) NULL;

ALTER TABLE users ADD UNIQUE KEY uq_users_name_type (account_type, display_name);
