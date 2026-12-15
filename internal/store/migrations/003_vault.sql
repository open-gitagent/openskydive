-- A computer's vault settings, nothing secret: kind, address or region,
-- tenant and client ids, how it signs in. NULL for none.
ALTER TABLE computers ADD COLUMN vault jsonb;
