-- A computer's Comm Head is reached over https, its certificate pinned by
-- the SHA-256 of its DER, in lowercase hex; '' for an http address, which
-- only this computer itself may have. A computer whose address or
-- certificate changed has its triggers paused until a person confirms it.
ALTER TABLE computers ADD COLUMN cert_sha256 text NOT NULL DEFAULT '';
ALTER TABLE computers ADD COLUMN triggers_paused boolean NOT NULL DEFAULT false;
