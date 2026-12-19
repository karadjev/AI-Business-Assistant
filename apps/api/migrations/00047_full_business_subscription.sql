-- +goose Up
-- +goose StatementBegin
INSERT INTO platform.agent_billing_prices(product_code,version,agent_id,amount)
VALUES('FULL_BUSINESS',1,'full_business',1800000);

CREATE OR REPLACE FUNCTION platform.agent_invoice_write(p_org uuid,p_key uuid,p_codes text[],p_actor uuid,p_origin text) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE invoice uuid; cost bigint; item_count int;
BEGIN
 SELECT sum(amount),count(*) INTO cost,item_count FROM platform.agent_billing_prices WHERE version=1 AND product_code=ANY(p_codes);
 IF item_count<>cardinality(p_codes) OR (coalesce('FULL_BUSINESS'=ANY(p_codes),false) AND item_count<>1) THEN RAISE EXCEPTION 'invalid products' USING ERRCODE='22023'; END IF;
 INSERT INTO platform.agent_invoices(organization_id,request_key,actor_id,amount,origin)
  VALUES(p_org,p_key,p_actor,cost,p_origin) RETURNING id INTO invoice;
 INSERT INTO platform.agent_invoice_lines(organization_id,invoice_id,product_code,price_version,agent_id,amount)
  SELECT p_org,invoice,product_code,version,agent_id,amount FROM platform.agent_billing_prices WHERE version=1 AND product_code=ANY(p_codes);
 RETURN invoice;
END $$;

CREATE OR REPLACE FUNCTION platform.agent_invoice_create(p_org uuid,p_key uuid,p_codes text[]) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE invoice uuid; old_codes text[];
BEGIN
 IF NOT platform.agent_billing_owner(p_org) THEN RAISE EXCEPTION 'test organization owner required' USING ERRCODE='42501'; END IF;
 IF p_key IS NULL OR coalesce(cardinality(p_codes),0) NOT BETWEEN 1 AND 7 THEN
  RAISE EXCEPTION 'invalid invoice selection' USING ERRCODE='22023';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 SELECT id INTO invoice FROM platform.agent_invoices WHERE organization_id=p_org AND request_key=p_key;
 IF FOUND THEN
  SELECT array_agg(product_code ORDER BY product_code) INTO old_codes FROM platform.agent_invoice_lines WHERE invoice_id=invoice;
  IF old_codes IS DISTINCT FROM ARRAY(SELECT unnest(p_codes) AS code ORDER BY code) THEN
   RAISE EXCEPTION 'idempotency key conflict' USING ERRCODE='23505';
  END IF;
  RETURN invoice;
 END IF;
 -- A change of plan takes effect at a paid-term boundary. No implicit
 -- proration, cancellation, or stacking across plans.
 IF EXISTS (
  SELECT 1 FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i
   ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
  WHERE i.organization_id=p_org AND i.captured_at IS NOT NULL AND i.refunded<i.amount
   AND l.ends_at>clock_timestamp()
   AND (l.product_code='FULL_BUSINESS') IS DISTINCT FROM ('FULL_BUSINESS'=ANY(p_codes))
 ) THEN RAISE EXCEPTION 'active term prevents a plan switch' USING ERRCODE='P4L02'; END IF;
 PERFORM platform.agent_checkout_enroll(p_org);
 RETURN platform.agent_invoice_write(p_org,p_key,p_codes,platform.current_user_id(),'owner');
END $$;

CREATE OR REPLACE FUNCTION platform.agent_access_model(p_org uuid) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT CASE
  WHEN s.agent_billing AND s.status='active' AND EXISTS(
   SELECT 1 FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i
    ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
   WHERE i.organization_id=p_org AND l.product_code='FULL_BUSINESS'
    AND i.captured_at IS NOT NULL AND i.refunded<i.amount
    AND l.starts_at<=statement_timestamp() AND l.ends_at>statement_timestamp()
  ) THEN 'full_business'
  WHEN s.agent_billing THEN 'individual'
  WHEN s.status='active' THEN 'legacy'
  WHEN s.status IS NULL AND o.is_test THEN 'synthetic'
  ELSE 'unavailable'
 END FROM platform.organizations o LEFT JOIN platform.commercial_subscriptions s ON s.organization_id=o.id
 WHERE o.id=p_org
$$;

CREATE OR REPLACE FUNCTION platform.agent_billing_allowed(p_org uuid,p_agent text,p_parent uuid,p_at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 WITH RECURSIVE ancestors(id,parent_id,agent_id) AS (
  SELECT t.id,t.parent_id,t.agent_id FROM platform.agent_tasks t
  WHERE (t.organization_id,t.id)=(p_org,p_parent)
  UNION ALL
  SELECT t.id,t.parent_id,t.agent_id FROM ancestors a JOIN platform.agent_tasks t
  ON (t.organization_id,t.id)=(p_org,a.parent_id)
 ) CYCLE id SET is_cycle USING path
 SELECT EXISTS(SELECT 1 FROM platform.agent_billing_prices WHERE agent_id=p_agent AND product_code<>'FULL_BUSINESS')
 AND (coalesce(platform.agent_access_model(p_org) IN ('synthetic','legacy'),false)
 OR (coalesce(platform.agent_access_model(p_org) IN ('individual','full_business'),false)
 AND EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE organization_id=p_org AND status='active')
 AND (p_parent IS NULL OR EXISTS(SELECT 1 FROM ancestors))
 AND NOT EXISTS(SELECT 1 FROM ancestors WHERE is_cycle)
 AND NOT EXISTS (
   SELECT 1 FROM (SELECT p_agent AS agent_id UNION SELECT a.agent_id FROM ancestors a) required
   WHERE NOT EXISTS (SELECT 1 FROM platform.agent_pilot_access g WHERE g.organization_id=p_org AND g.agent_id=required.agent_id AND g.expires_at>p_at)
   AND NOT EXISTS (SELECT 1 FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
     WHERE l.organization_id=p_org AND (l.agent_id=required.agent_id OR l.product_code='FULL_BUSINESS') AND i.captured_at IS NOT NULL AND i.refunded<i.amount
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
  WHERE p.version=1 AND p.product_code<>'FULL_BUSINESS' AND EXISTS(SELECT 1 FROM platform.commercial_subscriptions s WHERE s.organization_id=p_org AND s.agent_billing)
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

CREATE OR REPLACE FUNCTION platform.agent_renewal_products(p_org uuid,p_at timestamptz) RETURNS text[]
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 WITH captured AS (
  SELECT i.id,i.captured_at,i.refunded,i.amount,l.product_code,l.ends_at
  FROM platform.agent_invoices i JOIN platform.agent_invoice_lines l
   ON (l.organization_id,l.invoice_id)=(i.organization_id,i.id)
  WHERE i.organization_id=p_org AND i.captured_at IS NOT NULL
 ), current_plan AS (
  SELECT (product_code='FULL_BUSINESS') AS full_business FROM captured
  ORDER BY captured_at DESC,id DESC LIMIT 1
 ), boundary AS (
  SELECT c.captured_at,c.id FROM captured c CROSS JOIN current_plan p
  WHERE (c.product_code='FULL_BUSINESS')<>p.full_business
  ORDER BY c.captured_at DESC,c.id DESC LIMIT 1
 )
 SELECT array_agg(product_code ORDER BY product_code)
 FROM (
  SELECT DISTINCT ON (c.product_code) c.product_code,c.ends_at,c.refunded,c.amount
  FROM captured c
  WHERE NOT EXISTS(SELECT 1 FROM boundary b WHERE (c.captured_at,c.id)<=(b.captured_at,b.id))
  ORDER BY c.product_code,c.captured_at DESC,c.id DESC
 ) latest WHERE refunded<amount AND ends_at<=p_at
$$;

UPDATE platform.service_metadata SET version=47 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.agent_invoice_lines WHERE product_code='FULL_BUSINESS') THEN
  RAISE EXCEPTION 'rollback refused: preserve Full Business invoice history';
 END IF;
END $$;

CREATE OR REPLACE FUNCTION platform.agent_access_model(p_org uuid) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT CASE
  WHEN s.agent_billing THEN 'individual'
  WHEN s.status='active' THEN 'legacy'
  WHEN s.status IS NULL AND o.is_test THEN 'synthetic'
  ELSE 'unavailable'
 END FROM platform.organizations o LEFT JOIN platform.commercial_subscriptions s ON s.organization_id=o.id
 WHERE o.id=p_org
$$;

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

CREATE OR REPLACE FUNCTION platform.agent_renewal_products(p_org uuid,p_at timestamptz) RETURNS text[]
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT array_agg(product_code ORDER BY product_code)
 FROM (
  SELECT DISTINCT ON (l.product_code) l.product_code,l.ends_at,i.refunded,i.amount
  FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
  WHERE l.organization_id=p_org AND i.captured_at IS NOT NULL
  ORDER BY l.product_code,i.captured_at DESC,i.id DESC
 ) latest WHERE refunded<amount AND ends_at<=p_at
$$;

CREATE OR REPLACE FUNCTION platform.agent_invoice_write(p_org uuid,p_key uuid,p_codes text[],p_actor uuid,p_origin text) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE invoice uuid; cost bigint; item_count int;
BEGIN
 SELECT sum(amount),count(*) INTO cost,item_count FROM platform.agent_billing_prices WHERE version=1 AND product_code=ANY(p_codes);
 IF item_count<>cardinality(p_codes) THEN RAISE EXCEPTION 'invalid products' USING ERRCODE='22023'; END IF;
 INSERT INTO platform.agent_invoices(organization_id,request_key,actor_id,amount,origin)
  VALUES(p_org,p_key,p_actor,cost,p_origin) RETURNING id INTO invoice;
 INSERT INTO platform.agent_invoice_lines(organization_id,invoice_id,product_code,price_version,agent_id,amount)
  SELECT p_org,invoice,product_code,version,agent_id,amount FROM platform.agent_billing_prices WHERE version=1 AND product_code=ANY(p_codes);
 RETURN invoice;
END $$;

CREATE OR REPLACE FUNCTION platform.agent_invoice_create(p_org uuid,p_key uuid,p_codes text[]) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE invoice uuid; old_codes text[];
BEGIN
 IF NOT platform.agent_billing_owner(p_org) THEN RAISE EXCEPTION 'test organization owner required' USING ERRCODE='42501'; END IF;
 IF p_key IS NULL OR coalesce(cardinality(p_codes),0) NOT BETWEEN 1 AND 7 THEN
  RAISE EXCEPTION 'invalid invoice selection' USING ERRCODE='22023';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 SELECT id INTO invoice FROM platform.agent_invoices WHERE organization_id=p_org AND request_key=p_key;
 IF FOUND THEN
  SELECT array_agg(product_code ORDER BY product_code) INTO old_codes FROM platform.agent_invoice_lines WHERE invoice_id=invoice;
  IF old_codes IS DISTINCT FROM ARRAY(SELECT unnest(p_codes) AS code ORDER BY code) THEN
   RAISE EXCEPTION 'idempotency key conflict' USING ERRCODE='23505';
  END IF;
  RETURN invoice;
 END IF;
 PERFORM platform.agent_checkout_enroll(p_org);
 RETURN platform.agent_invoice_write(p_org,p_key,p_codes,platform.current_user_id(),'owner');
END $$;

DELETE FROM platform.agent_billing_prices WHERE product_code='FULL_BUSINESS' AND version=1;
UPDATE platform.service_metadata SET version=46 WHERE singleton;
-- +goose StatementEnd
