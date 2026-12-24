-- +goose Up
CREATE TABLE platform.account_mfa (
 user_id uuid PRIMARY KEY REFERENCES platform.users ON DELETE CASCADE,
 secret_cipher bytea NOT NULL,
 pending_until timestamptz NOT NULL,
 enabled boolean NOT NULL DEFAULT false,
 last_step bigint NOT NULL DEFAULT -1,
 recovery_hashes bytea[] NOT NULL DEFAULT '{}',
 CHECK (cardinality(recovery_hashes)<=10)
);
GRANT SELECT, INSERT, UPDATE ON platform.account_mfa TO aba_app;
-- +goose StatementBegin
CREATE FUNCTION platform.fresh_session_user(p_hash bytea) RETURNS uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT user_id FROM platform.sessions WHERE token_hash=p_hash AND revoked_at IS NULL
 AND expires_at>statement_timestamp() AND idle_expires_at>statement_timestamp()
 AND created_at>statement_timestamp()-interval '10 minutes'
$$;
CREATE FUNCTION platform.revoke_account_sessions(p_hash bytea) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 UPDATE platform.sessions SET revoked_at=now() WHERE revoked_at IS NULL AND user_id=(
 SELECT user_id FROM platform.sessions WHERE token_hash=p_hash AND revoked_at IS NULL
 AND expires_at>statement_timestamp() AND idle_expires_at>statement_timestamp())
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION platform.fresh_session_user(bytea),platform.revoke_account_sessions(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.fresh_session_user(bytea),platform.revoke_account_sessions(bytea) TO aba_app;
UPDATE platform.service_metadata SET version=52 WHERE singleton;
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT FROM platform.account_mfa WHERE enabled) THEN
  RAISE EXCEPTION 'rollback refused: preserve enrolled MFA';
 END IF;
END $$;
-- +goose StatementEnd
DROP FUNCTION platform.fresh_session_user(bytea),platform.revoke_account_sessions(bytea);
DROP TABLE platform.account_mfa;
UPDATE platform.service_metadata SET version=51 WHERE singleton;
