-- +goose Up
CREATE TABLE platform.legal_editions (
 version text PRIMARY KEY CHECK(version ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
 effective_at timestamptz NOT NULL,
 operator_name text NOT NULL CHECK(btrim(operator_name)<>''),
 proprietor text NOT NULL CHECK(btrim(proprietor)<>''),
 inn text NOT NULL CHECK(inn ~ '^[0-9]{12}$'),
 ogrnip text NOT NULL CHECK(ogrnip ~ '^[0-9]{15}$'),
 address text NOT NULL CHECK(btrim(address)<>''),
 contact text NOT NULL CHECK(contact ~ '^[^ @]+@[^ @]+$'),
 privacy_contact text NOT NULL CHECK(privacy_contact ~ '^[^ @]+@[^ @]+$'),
 consent_required boolean NOT NULL,
 documents jsonb NOT NULL,
 CHECK(jsonb_typeof(documents)='object' AND documents ?& ARRAY['terms','privacy','consent','marketing','offer','cookies','dpa'])
);
-- +goose StatementBegin
CREATE FUNCTION platform.validate_legal_edition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP <> 'INSERT' THEN RAISE EXCEPTION 'legal editions are immutable'; END IF;
 IF EXISTS(SELECT FROM jsonb_each(NEW.documents) d WHERE jsonb_typeof(d.value)<>'string' OR btrim(d.value #>> '{}')='') THEN
  RAISE EXCEPTION 'document text required';
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER legal_edition_guard BEFORE INSERT OR UPDATE OR DELETE ON platform.legal_editions FOR EACH ROW EXECUTE FUNCTION platform.validate_legal_edition();
CREATE TABLE platform.legal_activation (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 version text REFERENCES platform.legal_editions, owner_confirmed boolean NOT NULL DEFAULT false
);
-- +goose StatementBegin
CREATE FUNCTION platform.lock_legal_activation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(510028,1);
 RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER legal_activation_guard BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON platform.legal_activation FOR EACH STATEMENT EXECUTE FUNCTION platform.lock_legal_activation();
INSERT INTO platform.legal_activation(singleton) VALUES(true);
CREATE VIEW platform.active_legal AS SELECT e.* FROM platform.legal_activation a JOIN platform.legal_editions e USING(version)
 WHERE a.owner_confirmed AND e.effective_at<=now();
CREATE TABLE platform.legal_events (
 sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id uuid NOT NULL REFERENCES platform.users,
 version text NOT NULL REFERENCES platform.legal_editions,
 kind text NOT NULL CHECK(kind IN ('terms','consent','marketing','offer','dpa')),
 scope text NOT NULL DEFAULT '', accepted boolean NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX legal_event_lookup ON platform.legal_events(user_id,scope,kind,sequence DESC);
CREATE TABLE platform.privacy_requests (
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES platform.users,
 kind text NOT NULL CHECK(kind IN ('access','correction','deletion')),
 status text NOT NULL DEFAULT 'received' CHECK(status IN ('received','review','resolved','declined')),
 created_at timestamptz NOT NULL DEFAULT now()
);
GRANT SELECT ON platform.active_legal,platform.legal_editions TO aba_app;
GRANT SELECT, INSERT(user_id,version,kind,scope,accepted) ON platform.legal_events TO aba_app;
GRANT SELECT, INSERT(id,user_id,kind) ON platform.privacy_requests TO aba_app;
ALTER TABLE platform.email_login_challenges ADD COLUMN consent_version text REFERENCES platform.legal_editions;
UPDATE platform.service_metadata SET version=51 WHERE singleton;
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT FROM platform.legal_events) OR EXISTS(SELECT FROM platform.privacy_requests) OR EXISTS(SELECT FROM platform.legal_editions)
 THEN RAISE EXCEPTION 'rollback refused: preserve legal records'; END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE platform.email_login_challenges DROP COLUMN consent_version;
DROP TABLE platform.privacy_requests,platform.legal_events;
DROP VIEW platform.active_legal;
DROP TABLE platform.legal_activation,platform.legal_editions;
DROP FUNCTION platform.validate_legal_edition(),platform.lock_legal_activation();
UPDATE platform.service_metadata SET version=50 WHERE singleton;
