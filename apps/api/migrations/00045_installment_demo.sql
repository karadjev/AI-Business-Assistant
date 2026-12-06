-- +goose Up
CREATE TABLE platform.installment_demo_inquiries (
 organization_id uuid NOT NULL,
 conversation_id uuid NOT NULL,
 knowledge_id uuid NOT NULL,
 knowledge_version bigint NOT NULL CHECK(knowledge_version>0),
 consented_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(organization_id,conversation_id),
 FOREIGN KEY(organization_id,conversation_id) REFERENCES platform.conversations(organization_id,id),
 FOREIGN KEY(organization_id,knowledge_id) REFERENCES platform.knowledge_entries(organization_id,id)
);
ALTER TABLE platform.installment_demo_inquiries ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.installment_demo_inquiries FORCE ROW LEVEL SECURITY;
CREATE POLICY migration_owner ON platform.installment_demo_inquiries TO aba_migrator USING(true) WITH CHECK(true);
CREATE POLICY installment_staff_read ON platform.installment_demo_inquiries FOR SELECT TO aba_app USING(
 organization_id::text=current_setting('app.organization_id',true) AND platform.is_test_org(organization_id)
 AND platform.can_operate_orders(organization_id));
CREATE POLICY installment_owner_insert ON platform.installment_demo_inquiries FOR INSERT TO aba_app WITH CHECK(
 organization_id::text=current_setting('app.organization_id',true) AND platform.is_test_org(organization_id)
 AND platform.has_membership(organization_id,true));
CREATE POLICY installment_owner_delete ON platform.installment_demo_inquiries FOR DELETE TO aba_app USING(
 organization_id::text=current_setting('app.organization_id',true) AND platform.is_test_org(organization_id)
 AND platform.has_membership(organization_id,true));
GRANT SELECT,INSERT,DELETE ON platform.installment_demo_inquiries TO aba_app;
UPDATE platform.service_metadata SET version=45 WHERE singleton;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.installment_demo_inquiries) THEN
  RAISE EXCEPTION 'rollback refused: preserve inquiry and consent history';
 END IF;
END $$;
-- +goose StatementEnd
DROP TABLE platform.installment_demo_inquiries;
UPDATE platform.service_metadata SET version=44 WHERE singleton;
