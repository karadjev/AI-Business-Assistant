-- +goose Up
-- Existing approved editions retain their entrepreneurial status and identifiers.
ALTER TABLE platform.legal_editions
 ADD COLUMN seller_status text NOT NULL DEFAULT 'ip',
 ALTER COLUMN ogrnip DROP NOT NULL,
 ADD CONSTRAINT legal_seller_status CHECK (
   (seller_status='ip' AND ogrnip IS NOT NULL)
   OR (seller_status='self_employed' AND ogrnip IS NULL)
 );
UPDATE platform.service_metadata SET version=54 WHERE singleton;

-- +goose Down
-- SET NOT NULL refuses rollback if any self-employed edition must be preserved.
ALTER TABLE platform.legal_editions
 ALTER COLUMN ogrnip SET NOT NULL,
 DROP CONSTRAINT legal_seller_status,
 DROP COLUMN seller_status;
UPDATE platform.service_metadata SET version=53 WHERE singleton;
