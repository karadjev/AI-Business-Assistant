-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION platform.agent_billing_allowed(p_org uuid,p_agent text,p_parent uuid,p_at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 WITH RECURSIVE ancestors(id,parent_id,agent_id) AS (
  SELECT t.id,t.parent_id,t.agent_id FROM platform.agent_tasks t
  WHERE (t.organization_id,t.id)=(p_org,p_parent)
  UNION ALL
  SELECT t.id,t.parent_id,t.agent_id FROM ancestors a JOIN platform.agent_tasks t
  ON (t.organization_id,t.id)=(p_org,a.parent_id)
 ) CYCLE id SET is_cycle USING path
 SELECT NOT EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE organization_id=p_org AND agent_billing)
 OR (EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE organization_id=p_org AND status='active')
 AND (p_parent IS NULL OR EXISTS(SELECT 1 FROM ancestors))
 AND NOT EXISTS(SELECT 1 FROM ancestors WHERE is_cycle)
 AND NOT EXISTS (
   SELECT 1 FROM (SELECT p_agent AS agent_id UNION SELECT a.agent_id FROM ancestors a) required
   WHERE NOT EXISTS (SELECT 1 FROM platform.agent_pilot_access g WHERE g.organization_id=p_org AND g.agent_id=required.agent_id AND g.expires_at>p_at)
   AND NOT EXISTS (SELECT 1 FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
     WHERE l.organization_id=p_org AND l.agent_id=required.agent_id AND i.captured_at IS NOT NULL AND i.refunded<i.amount
       AND l.starts_at<=p_at AND l.ends_at>p_at)))
$$;

CREATE FUNCTION platform.enforce_reviewed_reply_entitlement() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE task platform.agent_tasks;
BEGIN
 SELECT t.* INTO task FROM platform.agent_tasks t JOIN platform.inbox_reply_drafts d
 ON (d.organization_id,d.conversation_id,d.task_id)=(t.organization_id,t.conversation_id,t.id)
 WHERE (d.organization_id,d.conversation_id,d.task_id)=(NEW.organization_id,NEW.conversation_id,NEW.id) AND d.status='pending';
 IF NOT FOUND THEN
  RAISE EXCEPTION 'pending reply draft required' USING ERRCODE='42501';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(NEW.organization_id::text,8381));
 IF NOT platform.agent_billing_allowed(NEW.organization_id,'customer',task.id,clock_timestamp()) THEN
  RAISE EXCEPTION 'agent entitlement required' USING ERRCODE='P4L01',DETAIL='entitlement';
 END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION platform.enforce_reviewed_reply_entitlement() FROM PUBLIC;
CREATE TRIGGER reviewed_reply_entitlement BEFORE INSERT ON platform.messages
 FOR EACH ROW WHEN(NEW.role='assistant' AND NEW.data @> '{"conversation_route":true,"reviewed":true}'::jsonb)
 EXECUTE FUNCTION platform.enforce_reviewed_reply_entitlement();

-- A template can reach WhatsApp financial admission outside the text window.
-- Template verification, consent and pricing still run before transport.
CREATE OR REPLACE FUNCTION platform.channel_admit_send(p_cap uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(
  SELECT 1 FROM platform.channel_outbox x
  JOIN platform.channel_integrations i ON (i.organization_id,i.id)=(x.organization_id,x.integration_id)
  JOIN platform.channel_principals p ON (p.organization_id,p.integration_id,p.external_user_id,p.conversation_id)=
    (x.organization_id,x.integration_id,x.external_user_id,x.conversation_id)
  JOIN platform.conversations c ON (c.organization_id,c.id)=(x.organization_id,x.conversation_id)
  WHERE x.capability=p_cap AND x.status='sending' AND x.lease_until>now()+interval '6 seconds'
   AND i.active AND i.sending_enabled AND i.mode='mock'
   AND (p.window_until>now() OR (i.channel='whatsapp' AND x.payload ? 'template_id'))
   AND c.status='open' AND c.expires_at>now()
   AND (x.role='staff' OR (c.control_mode='agent' AND platform.agent_billing_allowed(x.organization_id,'customer',NULL,clock_timestamp())))
 )
$$;
UPDATE platform.service_metadata SET version=43 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER reviewed_reply_entitlement ON platform.messages;
DROP FUNCTION platform.enforce_reviewed_reply_entitlement();
CREATE OR REPLACE FUNCTION platform.agent_billing_allowed(p_org uuid,p_agent text,p_parent uuid,p_at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT NOT EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE organization_id=p_org AND agent_billing)
 OR (EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE organization_id=p_org AND status='active')
 AND NOT EXISTS (
   SELECT 1 FROM (
    SELECT p_agent AS agent_id UNION SELECT t.agent_id FROM platform.agent_tasks t WHERE t.organization_id=p_org AND t.id=p_parent
   ) required
   WHERE NOT EXISTS (SELECT 1 FROM platform.agent_pilot_access g WHERE g.organization_id=p_org AND g.agent_id=required.agent_id AND g.expires_at>p_at)
   AND NOT EXISTS (SELECT 1 FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
     WHERE l.organization_id=p_org AND l.agent_id=required.agent_id AND i.captured_at IS NOT NULL AND i.refunded<i.amount
       AND l.starts_at<=p_at AND l.ends_at>p_at)))
$$;
CREATE OR REPLACE FUNCTION platform.channel_admit_send(p_cap uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ SELECT EXISTS(SELECT 1 FROM platform.channel_outbox x JOIN platform.channel_integrations i ON i.id=x.integration_id JOIN platform.channel_principals p ON p.conversation_id=x.conversation_id JOIN platform.conversations c ON c.id=x.conversation_id WHERE x.capability=p_cap AND x.status='sending' AND x.lease_until>now()+interval '6 seconds' AND i.active AND i.sending_enabled AND i.mode='mock' AND p.window_until>now() AND c.status='open' AND c.expires_at>now() AND (x.role='staff' OR (c.control_mode='agent' AND platform.agent_billing_allowed(x.organization_id,'customer',NULL,clock_timestamp())))) $$;
UPDATE platform.service_metadata SET version=42 WHERE singleton;
-- +goose StatementEnd
