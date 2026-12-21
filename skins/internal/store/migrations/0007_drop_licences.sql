-- 0007_drop_licences.sql — the product is free: the licence of an account is
-- no longer a condition of anything.
--
-- The tables are dropped and not emptied: a row that records a seat, a device or
-- a revoked licence is not data this product reads any more, and leaving it in
-- the database keeps a record of an account's devices that nothing needs.
--
-- A running deployment that still holds a licence key is not broken by this: the
-- key is read by a service that no longer asks it anything, and the next start
-- answers without it.

DROP TABLE IF EXISTS licence_devices;

DROP TABLE IF EXISTS licences;
