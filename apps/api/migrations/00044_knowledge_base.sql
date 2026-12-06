-- +goose Up
CREATE TABLE platform.knowledge_entries (
 organization_id uuid NOT NULL REFERENCES platform.organizations(id),
 id uuid NOT NULL,
 question text NOT NULL CHECK(length(btrim(question)) BETWEEN 1 AND 300),
 question_key text NOT NULL CHECK(length(question_key) BETWEEN 1 AND 300),
 answer text NOT NULL CHECK(length(btrim(answer)) BETWEEN 1 AND 850),
 category text NOT NULL CHECK(length(btrim(category)) BETWEEN 1 AND 60),
 status text NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','approved','archived')),
 version bigint NOT NULL DEFAULT 1 CHECK(version>0),
 updated_at timestamptz NOT NULL DEFAULT now(),
 approved_by uuid REFERENCES platform.users(id),
 CHECK(status<>'approved' OR approved_by IS NOT NULL),
 PRIMARY KEY(organization_id,id)
);
CREATE UNIQUE INDEX knowledge_active_question ON platform.knowledge_entries(organization_id,question_key) WHERE status<>'archived';
ALTER TABLE platform.knowledge_entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.knowledge_entries FORCE ROW LEVEL SECURITY;
CREATE POLICY migration_owner ON platform.knowledge_entries TO aba_migrator USING(true) WITH CHECK(true);
CREATE POLICY knowledge_owner_read ON platform.knowledge_entries FOR SELECT TO aba_app USING(
 organization_id::text=current_setting('app.organization_id',true) AND platform.has_membership(organization_id,true));
CREATE POLICY knowledge_owner_insert ON platform.knowledge_entries FOR INSERT TO aba_app WITH CHECK(
 organization_id::text=current_setting('app.organization_id',true) AND platform.has_membership(organization_id,true)
 AND status='draft' AND approved_by IS NULL);
CREATE POLICY knowledge_owner_update ON platform.knowledge_entries FOR UPDATE TO aba_app USING(
 organization_id::text=current_setting('app.organization_id',true) AND platform.has_membership(organization_id,true)
) WITH CHECK(
 organization_id::text=current_setting('app.organization_id',true) AND platform.has_membership(organization_id,true)
 AND (status<>'approved' OR approved_by=platform.current_user_id()));
GRANT SELECT,INSERT,UPDATE ON platform.knowledge_entries TO aba_app;

-- +goose StatementBegin
CREATE FUNCTION platform.communication_context(p_org uuid,p_conv uuid,p_key text)
RETURNS TABLE(model text, industry text, entry_id uuid, entry_version bigint, answer text, category text, auto_enabled boolean, review_enabled boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT o.business_model,o.industry_profile,k.id,k.version,k.answer,k.category,coalesce(a.auto_enabled,true),o.inbox_review_enabled
 FROM platform.organizations o JOIN platform.conversations c ON c.organization_id=o.id AND c.id=p_conv
 LEFT JOIN platform.knowledge_entries k ON k.organization_id=o.id AND k.question_key=p_key AND k.status='approved'
 LEFT JOIN platform.ai_settings a ON a.organization_id=o.id
 WHERE o.id=p_org AND o.is_test AND c.status='open' AND c.expires_at>now() AND (
  (p_org::text=current_setting('app.organization_id',true) AND platform.can_operate_orders(p_org))
  OR platform.telegram_scope(p_org,p_conv) OR platform.channel_scope(p_org,p_conv))
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION platform.communication_context(uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.communication_context(uuid,uuid,text) TO aba_app;
UPDATE platform.service_metadata SET version=44 WHERE singleton;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.knowledge_entries) THEN
  RAISE EXCEPTION 'rollback refused: preserve knowledge history';
 END IF;
END $$;
-- +goose StatementEnd
DROP FUNCTION platform.communication_context(uuid,uuid,text);
DROP TABLE platform.knowledge_entries;
UPDATE platform.service_metadata SET version=43 WHERE singleton;
