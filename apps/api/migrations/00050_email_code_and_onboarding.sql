-- +goose Up
CREATE TABLE platform.email_login_challenges (
 address_key bytea PRIMARY KEY CHECK(octet_length(address_key)=32),
 id uuid NOT NULL UNIQUE,
 code_mac bytea NOT NULL CHECK(octet_length(code_mac)=32),
 sent_at timestamptz NOT NULL,
 expires_at timestamptz NOT NULL,
 attempts integer NOT NULL DEFAULT 0 CHECK(attempts BETWEEN 0 AND 5),
 consumed_at timestamptz
);
CREATE INDEX email_login_expiry ON platform.email_login_challenges(expires_at);
GRANT SELECT, INSERT, UPDATE, DELETE ON platform.email_login_challenges TO aba_app;
ALTER TABLE platform.users
 ADD COLUMN accepted_legal_version text,
 ADD COLUMN accepted_legal_at timestamptz,
 ADD COLUMN onboarding_draft jsonb NOT NULL DEFAULT '{}'::jsonb,
 ADD COLUMN onboarding_revision bigint NOT NULL DEFAULT 0,
 ADD CONSTRAINT accepted_legal_pair CHECK ((accepted_legal_version IS NULL) = (accepted_legal_at IS NULL));
UPDATE platform.service_metadata SET version=50 WHERE singleton;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.users WHERE accepted_legal_at IS NOT NULL OR onboarding_revision<>0)
    OR EXISTS(SELECT 1 FROM platform.email_login_challenges WHERE expires_at>now() AND consumed_at IS NULL) THEN
  RAISE EXCEPTION 'rollback refused: preserve acceptance, onboarding and pending login codes';
 END IF;
END $$;
-- +goose StatementEnd
DROP TABLE platform.email_login_challenges;
ALTER TABLE platform.users DROP CONSTRAINT accepted_legal_pair,
 DROP COLUMN accepted_legal_version, DROP COLUMN accepted_legal_at,
 DROP COLUMN onboarding_draft, DROP COLUMN onboarding_revision;
UPDATE platform.service_metadata SET version=49 WHERE singleton;
