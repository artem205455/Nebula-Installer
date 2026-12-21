-- 0004_account_type.sql — the two identities of docs/CONTRACT-SKINS.md §2.1.
--
-- users.account_type is an ENUM of the identities the product keeps apart: a
-- Microsoft account that owns Minecraft Java Edition, and a Nebula Account. The
-- value 'guest' is the name an earlier release used for an account without
-- Minecraft; it is kept so an existing row stays readable, and the service reads
-- it as a Nebula account.
--
-- Widening an ENUM keeps every value that is already stored, so no row is
-- rewritten and no account changes its identity. It is the one MODIFY this
-- schema allows, and the schema guard of internal/store names it explicitly.

ALTER TABLE users MODIFY COLUMN account_type ENUM('microsoft','guest','nebula') NOT NULL;
