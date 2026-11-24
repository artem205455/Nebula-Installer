-- 0002_link_code_hash.sql — the code the site is given, which §3 does not name.
--
-- §6.2 hands the user a short code (NBL-XXXX-XXXX) and §6.3 receives only that
-- code back, so a row has to be found by the code. §3 has no column for it: the
-- code is not the state (the launcher polls with the state), and it cannot be
-- derived from the state without making one secret out of another. This is the
-- contract's gap, recorded in skins/README.md and reported, and the migration
-- is additive: no table of 0001 is dropped, retyped or rewritten.
--
-- Only the SHA-256 is kept, exactly like tokens.token_hash, so the database
-- never holds a value a person could type. The column is NULL for a row that
-- was created before this migration: such a row cannot be confirmed, which is
-- the safe reading of a linking attempt this service cannot recognise.

ALTER TABLE link_codes ADD COLUMN code_hash BINARY(32) NULL AFTER state_hash;

ALTER TABLE link_codes ADD UNIQUE KEY uq_link_codes_code (code_hash);
