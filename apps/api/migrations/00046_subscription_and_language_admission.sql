-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION platform.agent_access_model(p_org uuid) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT CASE
  WHEN s.agent_billing THEN 'individual'
  WHEN s.status='active' THEN 'legacy'
  WHEN s.status IS NULL AND o.is_test THEN 'synthetic'
  ELSE 'unavailable'
 END FROM platform.organizations o LEFT JOIN platform.commercial_subscriptions s ON s.organization_id=o.id
 WHERE o.id=p_org
$$;
REVOKE ALL ON FUNCTION platform.agent_access_model(uuid) FROM PUBLIC;

CREATE OR REPLACE FUNCTION platform.agent_billing_allowed(p_org uuid,p_agent text,p_parent uuid,p_at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 WITH RECURSIVE ancestors(id,parent_id,agent_id) AS (
  SELECT t.id,t.parent_id,t.agent_id FROM platform.agent_tasks t
  WHERE (t.organization_id,t.id)=(p_org,p_parent)
  UNION ALL
  SELECT t.id,t.parent_id,t.agent_id FROM ancestors a JOIN platform.agent_tasks t
  ON (t.organization_id,t.id)=(p_org,a.parent_id)
 ) CYCLE id SET is_cycle USING path
 SELECT EXISTS(SELECT 1 FROM platform.agent_billing_prices WHERE agent_id=p_agent)
 AND (coalesce(platform.agent_access_model(p_org) IN ('synthetic','legacy'),false)
 OR (coalesce(platform.agent_access_model(p_org)='individual',false)
 AND EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE organization_id=p_org AND status='active')
 AND (p_parent IS NULL OR EXISTS(SELECT 1 FROM ancestors))
 AND NOT EXISTS(SELECT 1 FROM ancestors WHERE is_cycle)
 AND NOT EXISTS (
   SELECT 1 FROM (SELECT p_agent AS agent_id UNION SELECT a.agent_id FROM ancestors a) required
   WHERE NOT EXISTS (SELECT 1 FROM platform.agent_pilot_access g WHERE g.organization_id=p_org AND g.agent_id=required.agent_id AND g.expires_at>p_at)
   AND NOT EXISTS (SELECT 1 FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
     WHERE l.organization_id=p_org AND l.agent_id=required.agent_id AND i.captured_at IS NOT NULL AND i.refunded<i.amount
       AND l.starts_at<=p_at AND l.ends_at>p_at))))
$$;

CREATE OR REPLACE FUNCTION platform.agent_billing_state(p_org uuid,p_invoice uuid DEFAULT NULL) RETURNS jsonb
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT platform.has_membership(p_org,true) THEN RAISE EXCEPTION 'organization owner required' USING ERRCODE='42501'; END IF;
 RETURN jsonb_build_object('access_model',platform.agent_access_model(p_org),
 'test_checkout',platform.is_test_org(p_org),
 'auto_renew',coalesce((SELECT s.auto_renew FROM platform.commercial_subscriptions s WHERE organization_id=p_org),false),
 'active_products',coalesce((SELECT jsonb_agg(p.product_code ORDER BY p.product_code) FROM platform.agent_billing_prices p
  WHERE p.version=1 AND EXISTS(SELECT 1 FROM platform.commercial_subscriptions s WHERE s.organization_id=p_org AND s.agent_billing)
  AND platform.agent_billing_allowed(p_org,p.agent_id,NULL,statement_timestamp())),'[]'::jsonb),
 'invoices',coalesce((SELECT jsonb_agg(entry ORDER BY created_at DESC,id DESC) FROM (
   SELECT i.created_at,i.id,(to_jsonb(i)-'organization_id'-'actor_id'-'request_key')||jsonb_build_object(
    'status',CASE WHEN i.captured_at IS NULL THEN 'pending' WHEN i.refunded=i.amount THEN 'refunded' WHEN i.refunded>0 THEN 'partially_refunded' ELSE 'paid' END,
    'lines',(SELECT jsonb_agg(to_jsonb(l)-'organization_id'-'invoice_id' ORDER BY product_code) FROM platform.agent_invoice_lines l WHERE l.invoice_id=i.id),
    'payments',coalesce((SELECT jsonb_agg(to_jsonb(e)-'organization_id'-'invoice_id' ORDER BY recorded_at,event_id)
     FROM platform.agent_payment_events e WHERE e.invoice_id=i.id),'[]'::jsonb)) entry
   FROM platform.agent_invoices i WHERE i.organization_id=p_org AND (p_invoice IS NULL OR i.id=p_invoice)
   ORDER BY i.created_at DESC,i.id DESC LIMIT 50) rows),'[]'::jsonb));
END $$;

CREATE FUNCTION platform.communication_faq(p_org uuid,p_conv uuid,p_text text)
RETURNS TABLE(question text,answer text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT k.question,k.answer FROM platform.knowledge_entries k
 WHERE k.organization_id=p_org AND k.status='approved'
 AND EXISTS(SELECT 1 FROM platform.communication_context(p_org,p_conv,'') c WHERE c.auto_enabled AND NOT c.review_enabled)
 ORDER BY (
  SELECT count(*) FROM unnest(tsvector_to_array(to_tsvector('pg_catalog.russian', k.question))) term
  WHERE term=ANY(tsvector_to_array(to_tsvector('pg_catalog.russian', left(coalesce(p_text,''),2000))))
 ) DESC,k.updated_at DESC,k.id
 LIMIT 5
$$;
REVOKE ALL ON FUNCTION platform.communication_faq(uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.communication_faq(uuid,uuid,text) TO aba_app;

CREATE FUNCTION platform.agent_verify_lease(p_org uuid,p_task uuid,p_lease uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.agent_lease_task(p_task,p_lease) t WHERE t.organization_id=p_org)
$$;
REVOKE ALL ON FUNCTION platform.agent_verify_lease(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_verify_lease(uuid,uuid,uuid) TO aba_app;
CREATE FUNCTION platform.agent_staff_workflow_allowed(p_org uuid,p_conv uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT p_org::text IS NOT DISTINCT FROM current_setting('app.organization_id',true)
  AND platform.is_test_org(p_org) AND platform.can_operate_orders(p_org)
  AND EXISTS(SELECT 1 FROM platform.conversations WHERE organization_id=p_org AND id=p_conv
   AND status='open' AND expires_at>statement_timestamp())
  AND platform.agent_billing_allowed(p_org,'customer',NULL,clock_timestamp())
$$;
REVOKE ALL ON FUNCTION platform.agent_staff_workflow_allowed(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_staff_workflow_allowed(uuid,uuid) TO aba_app;

UPDATE platform.service_metadata SET version=46 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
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

CREATE OR REPLACE FUNCTION platform.agent_billing_state(p_org uuid,p_invoice uuid DEFAULT NULL) RETURNS jsonb
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF NOT platform.agent_billing_owner(p_org) THEN RAISE EXCEPTION 'test organization owner required' USING ERRCODE='42501'; END IF;
 RETURN jsonb_build_object('auto_renew',coalesce((SELECT s.auto_renew FROM platform.commercial_subscriptions s WHERE organization_id=p_org),false),
 'active_products',coalesce((SELECT jsonb_agg(p.product_code ORDER BY p.product_code) FROM platform.agent_billing_prices p
  WHERE p.version=1 AND EXISTS(SELECT 1 FROM platform.commercial_subscriptions s WHERE s.organization_id=p_org AND s.agent_billing)
  AND platform.agent_billing_allowed(p_org,p.agent_id,NULL,statement_timestamp())),'[]'::jsonb),
 'invoices',coalesce((SELECT jsonb_agg(entry ORDER BY created_at DESC,id DESC) FROM (
   SELECT i.created_at,i.id,(to_jsonb(i)-'organization_id'-'actor_id'-'request_key')||jsonb_build_object(
    'status',CASE WHEN i.captured_at IS NULL THEN 'pending' WHEN i.refunded=i.amount THEN 'refunded' WHEN i.refunded>0 THEN 'partially_refunded' ELSE 'paid' END,
    'lines',(SELECT jsonb_agg(to_jsonb(l)-'organization_id'-'invoice_id' ORDER BY product_code) FROM platform.agent_invoice_lines l WHERE l.invoice_id=i.id),
    'payments',coalesce((SELECT jsonb_agg(to_jsonb(e)-'organization_id'-'invoice_id' ORDER BY recorded_at,event_id)
     FROM platform.agent_payment_events e WHERE e.invoice_id=i.id),'[]'::jsonb)) entry
   FROM platform.agent_invoices i WHERE i.organization_id=p_org AND (p_invoice IS NULL OR i.id=p_invoice)
   ORDER BY i.created_at DESC,i.id DESC LIMIT 50) rows),'[]'::jsonb));
END $$;
DROP FUNCTION platform.agent_staff_workflow_allowed(uuid,uuid),platform.communication_faq(uuid,uuid,text),platform.agent_access_model(uuid),platform.agent_verify_lease(uuid,uuid,uuid);
UPDATE platform.service_metadata SET version=45 WHERE singleton;
-- +goose StatementEnd
