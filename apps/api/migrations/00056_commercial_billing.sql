-- +goose Up
-- +goose StatementBegin
-- Merchant selection and approval are administered outside the application.
-- The simulator and the commercial provider cannot settle each other's invoices.
CREATE TABLE platform.yoo_admission (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 proof_hash bytea NOT NULL CHECK(octet_length(proof_hash)=32),
 test_mode boolean NOT NULL,
 legal_version text NOT NULL REFERENCES platform.legal_editions(version),
 enabled boolean NOT NULL DEFAULT false
);
CREATE TABLE platform.yoo_payments (
 organization_id uuid NOT NULL, invoice_id uuid PRIMARY KEY,
 provider_id text UNIQUE CHECK(provider_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 refund_id text UNIQUE CHECK(refund_id ~ '^[A-Za-z0-9_-]{1,64}$'),
 capture_event uuid NOT NULL DEFAULT gen_random_uuid(),
 refund_event uuid NOT NULL DEFAULT gen_random_uuid(),
 FOREIGN KEY (organization_id,invoice_id) REFERENCES platform.agent_invoices(organization_id,id)
);
ALTER TABLE platform.yoo_admission ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.yoo_admission FORCE ROW LEVEL SECURITY;
ALTER TABLE platform.yoo_payments ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.yoo_payments FORCE ROW LEVEL SECURITY;
CREATE POLICY migration_owner ON platform.yoo_admission TO aba_migrator USING(true) WITH CHECK(true);
CREATE POLICY migration_owner ON platform.yoo_payments TO aba_migrator USING(true) WITH CHECK(true);
REVOKE ALL ON platform.yoo_admission,platform.yoo_payments FROM PUBLIC,aba_app;
ALTER TABLE platform.agent_invoices ADD COLUMN cancelled_at timestamptz;
ALTER TABLE platform.agent_invoices ADD CHECK(cancelled_at IS NULL OR captured_at IS NULL);
DROP INDEX platform.one_pending_agent_invoice;
CREATE UNIQUE INDEX one_pending_agent_invoice ON platform.agent_invoices(organization_id)
 WHERE captured_at IS NULL AND cancelled_at IS NULL;

CREATE FUNCTION platform.yoo_available(p_proof bytea,p_org uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT p_org::text IS NOT DISTINCT FROM current_setting('app.organization_id',true)
 AND platform.has_membership(p_org,true) AND EXISTS(
 SELECT 1 FROM platform.yoo_admission a JOIN platform.active_legal e ON e.version=a.legal_version
 JOIN platform.organizations o ON o.id=p_org AND o.is_test=a.test_mode
 JOIN platform.account_mfa m ON m.user_id=platform.current_user_id() AND m.enabled
 WHERE a.enabled AND a.proof_hash=sha256(p_proof) AND octet_length(p_proof)=32
 AND NOT EXISTS(SELECT 1 FROM platform.commercial_subscriptions s WHERE s.organization_id=p_org AND s.status<>'active'))
$$;
CREATE OR REPLACE FUNCTION platform.yoo_issue(p_proof bytea,p_org uuid,p_key uuid,p_codes text[],p_edition text) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE invoice uuid; old_codes text[];
BEGIN
 IF NOT platform.yoo_available(p_proof,p_org) OR NOT EXISTS(SELECT 1 FROM platform.active_legal WHERE version=p_edition)
 THEN RAISE EXCEPTION 'commercial checkout denied' USING ERRCODE='42501'; END IF;
 IF p_key IS NULL OR coalesce(cardinality(p_codes),0) NOT BETWEEN 1 AND 7 THEN
  RAISE EXCEPTION 'invalid invoice selection' USING ERRCODE='22023';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 SELECT id INTO invoice FROM platform.agent_invoices WHERE organization_id=p_org AND request_key=p_key;
 IF FOUND THEN
  IF NOT EXISTS(SELECT 1 FROM platform.yoo_payments WHERE organization_id=p_org AND invoice_id=invoice)
  THEN RAISE EXCEPTION 'invoice provider conflict' USING ERRCODE='23505'; END IF;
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
 INSERT INTO platform.commercial_subscriptions(organization_id,plan_code,status,agent_billing)
 VALUES(p_org,'standard','active',true) ON CONFLICT(organization_id) DO NOTHING;
 IF NOT EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE organization_id=p_org AND agent_billing AND status='active')
 THEN RAISE EXCEPTION 'subscription not admitted' USING ERRCODE='42501'; END IF;
 invoice:=platform.agent_invoice_write(p_org,p_key,p_codes,platform.current_user_id(),'owner');
 INSERT INTO platform.yoo_payments(organization_id,invoice_id) VALUES(p_org,invoice);
 RETURN invoice;
END $$;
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
    'status',CASE WHEN i.cancelled_at IS NOT NULL THEN 'cancelled' WHEN i.captured_at IS NULL THEN 'pending' WHEN i.refunded=i.amount THEN 'refunded' WHEN i.refunded>0 THEN 'partially_refunded' ELSE 'paid' END,
    'lines',(SELECT jsonb_agg(to_jsonb(l)-'organization_id'-'invoice_id' ORDER BY product_code) FROM platform.agent_invoice_lines l WHERE l.invoice_id=i.id),
    'payments',coalesce((SELECT jsonb_agg(to_jsonb(e)-'organization_id'-'invoice_id' ORDER BY recorded_at,event_id)
     FROM platform.agent_payment_events e WHERE e.invoice_id=i.id),'[]'::jsonb)) entry
   FROM platform.agent_invoices i WHERE i.organization_id=p_org AND (p_invoice IS NULL OR i.id=p_invoice)
   ORDER BY i.created_at DESC,i.id DESC LIMIT 50) rows),'[]'::jsonb));
END $$;

CREATE OR REPLACE FUNCTION platform.agent_settle_verified(p_event uuid,p_org uuid,p_invoice uuid,p_kind text,p_currency text,p_amount bigint)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE i platform.agent_invoices; previous platform.agent_payment_events; confirmed timestamptz;
BEGIN
 IF p_event IS NULL OR p_invoice IS NULL OR p_amount IS NULL OR p_amount<1 OR p_kind IS NULL
  OR p_kind NOT IN ('capture','refund') THEN RAISE EXCEPTION 'invalid payment event' USING ERRCODE='22023'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 SELECT * INTO i FROM platform.agent_invoices WHERE id=p_invoice AND organization_id=p_org FOR UPDATE;
 IF NOT FOUND OR i.currency IS DISTINCT FROM p_currency THEN RAISE EXCEPTION 'invoice mismatch' USING ERRCODE='22023'; END IF;
 SELECT * INTO previous FROM platform.agent_payment_events WHERE event_id=p_event;
 IF FOUND THEN
  IF (previous.organization_id,previous.invoice_id,previous.kind,previous.currency,previous.amount)
   IS DISTINCT FROM (p_org,p_invoice,p_kind,p_currency,p_amount)
   THEN RAISE EXCEPTION 'event conflict' USING ERRCODE='23505'; END IF;
  RETURN false;
 END IF;
 IF (p_kind='capture' AND (p_amount<>i.amount OR i.captured_at IS NOT NULL))
    OR (p_kind='refund' AND p_amount>i.amount-i.refunded)
    OR (SELECT count(*) FROM platform.agent_payment_events WHERE invoice_id=i.id)>=100 THEN
  RAISE EXCEPTION 'invalid payment transition' USING ERRCODE='22023';
 END IF;
 INSERT INTO platform.agent_payment_events(event_id,organization_id,invoice_id,kind,amount,currency)
 VALUES(p_event,p_org,p_invoice,p_kind,p_amount,p_currency);
 IF p_kind='refund' THEN
  UPDATE platform.agent_invoices SET refunded=refunded+p_amount WHERE id=i.id;
 ELSE
  confirmed:=clock_timestamp();
  UPDATE platform.agent_invoices SET captured_at=confirmed WHERE id=i.id;
  IF i.refunded<i.amount THEN
   WITH periods AS (
    SELECT l.product_code,greatest(confirmed,(
     SELECT max(old.ends_at) FROM platform.agent_invoice_lines old JOIN platform.agent_invoices paid ON paid.id=old.invoice_id
     WHERE old.organization_id=p_org AND old.agent_id=l.agent_id AND paid.captured_at IS NOT NULL AND paid.refunded<paid.amount
     )) AS start_at FROM platform.agent_invoice_lines l WHERE l.invoice_id=i.id)
   UPDATE platform.agent_invoice_lines l SET starts_at=p.start_at,ends_at=((p.start_at AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC'
    FROM periods p WHERE l.invoice_id=i.id AND l.product_code=p.product_code;
  END IF;
 END IF;
 RETURN true;
END $$;
REVOKE ALL ON FUNCTION platform.agent_settle_verified(uuid,uuid,uuid,text,text,bigint) FROM PUBLIC,aba_app;
CREATE OR REPLACE FUNCTION platform.agent_payment_apply(p_proof bytea,p_event uuid,p_org uuid,p_invoice uuid,p_kind text,p_currency text,p_amount bigint)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF octet_length(p_proof) IS DISTINCT FROM 32 OR NOT EXISTS(
  SELECT 1 FROM platform.agent_payment_simulator WHERE singleton AND proof_hash=sha256(p_proof))
  OR NOT EXISTS (SELECT 1 FROM platform.organizations WHERE id=p_org AND is_test) THEN
  RAISE EXCEPTION 'simulator proof required' USING ERRCODE='42501';
 END IF;
 RETURN platform.agent_settle_verified(p_event,p_org,p_invoice,p_kind,p_currency,p_amount);
END $$;

-- Lookup only by a bound provider ID, never by metadata from a notification.
CREATE FUNCTION platform.yoo_lookup(p_proof bytea,p_payment text)
RETURNS TABLE(org uuid,invoice uuid,amount bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT i.organization_id,i.id,i.amount FROM platform.yoo_payments p
 JOIN platform.agent_invoices i ON i.id=p.invoice_id AND i.organization_id=p.organization_id
 JOIN platform.yoo_admission a ON a.proof_hash=sha256(p_proof)
 JOIN platform.organizations o ON o.id=i.organization_id AND o.is_test=a.test_mode
 WHERE p.provider_id=p_payment AND octet_length(p_proof)=32
$$;
CREATE FUNCTION platform.yoo_bind(p_proof bytea,p_org uuid,p_invoice uuid,p_payment text)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF NOT platform.yoo_available(p_proof,p_org) OR p_payment IS NULL THEN RETURN false; END IF;
 UPDATE platform.yoo_payments SET provider_id=p_payment
 WHERE invoice_id=p_invoice AND organization_id=p_org AND (provider_id IS NULL OR provider_id=p_payment);
 RETURN FOUND;
END $$;
CREATE FUNCTION platform.yoo_settle(p_proof bytea,p_payment text,p_status text,p_refund text,p_amount bigint)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE p platform.yoo_payments; i platform.agent_invoices; org_id uuid;
BEGIN
 SELECT org INTO org_id FROM platform.yoo_lookup(p_proof,p_payment);
 IF NOT FOUND THEN RAISE EXCEPTION 'unknown provider payment' USING ERRCODE='42501'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(org_id::text,8381));
 SELECT * INTO STRICT p FROM platform.yoo_payments WHERE provider_id=p_payment FOR UPDATE;
 SELECT * INTO STRICT i FROM platform.agent_invoices WHERE id=p.invoice_id AND organization_id=org_id FOR UPDATE;
 IF i.amount IS DISTINCT FROM p_amount THEN RAISE EXCEPTION 'amount mismatch' USING ERRCODE='22023'; END IF;
 IF p_status='canceled' AND i.captured_at IS NULL AND p_refund IS NULL THEN
  UPDATE platform.agent_invoices SET cancelled_at=clock_timestamp() WHERE id=i.id AND cancelled_at IS NULL;
  RETURN FOUND;
 END IF;
 IF i.cancelled_at IS NOT NULL THEN RAISE EXCEPTION 'cancelled invoice' USING ERRCODE='22023'; END IF;
 IF p_status='succeeded' AND p_refund IS NULL THEN
  RETURN platform.agent_settle_verified(p.capture_event,org_id,i.id,'capture','RUB',i.amount);
 END IF;
 IF p_status='refund' AND p_refund IS NOT NULL AND i.captured_at IS NOT NULL AND
 (p.refund_id IS NULL OR p.refund_id=p_refund) THEN
  UPDATE platform.yoo_payments SET refund_id=p_refund WHERE invoice_id=i.id;
  RETURN platform.agent_settle_verified(p.refund_event,org_id,i.id,'refund','RUB',i.amount);
 END IF;
 RAISE EXCEPTION 'invalid provider state' USING ERRCODE='22023';
END $$;
REVOKE ALL ON FUNCTION platform.yoo_available(bytea,uuid),platform.yoo_issue(bytea,uuid,uuid,text[],text),
 platform.yoo_lookup(bytea,text),platform.yoo_bind(bytea,uuid,uuid,text),platform.yoo_settle(bytea,text,text,text,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.yoo_available(bytea,uuid),platform.yoo_issue(bytea,uuid,uuid,text[],text),
 platform.yoo_lookup(bytea,text),platform.yoo_bind(bytea,uuid,uuid,text),platform.yoo_settle(bytea,text,text,text,bigint) TO aba_app;
UPDATE platform.service_metadata SET version=56 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.yoo_payments) OR EXISTS(SELECT 1 FROM platform.yoo_admission)
 THEN RAISE EXCEPTION 'retain provider records'; END IF;
END $$;
CREATE OR REPLACE FUNCTION platform.agent_payment_apply(p_proof bytea,p_event uuid,p_org uuid,p_invoice uuid,p_kind text,p_currency text,p_amount bigint)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE i platform.agent_invoices; previous platform.agent_payment_events; confirmed timestamptz;
BEGIN
 IF octet_length(p_proof) IS DISTINCT FROM 32 OR NOT EXISTS(
  SELECT 1 FROM platform.agent_payment_simulator WHERE singleton AND proof_hash=sha256(p_proof))
  OR NOT EXISTS (SELECT 1 FROM platform.organizations WHERE id=p_org AND is_test) THEN
  RAISE EXCEPTION 'simulator proof required' USING ERRCODE='42501';
 END IF;
 IF p_event IS NULL OR p_invoice IS NULL OR p_amount IS NULL OR p_amount<1 OR p_kind IS NULL
  OR p_kind NOT IN ('capture','refund') THEN RAISE EXCEPTION 'invalid payment event' USING ERRCODE='22023'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 SELECT * INTO i FROM platform.agent_invoices WHERE id=p_invoice AND organization_id=p_org FOR UPDATE;
 IF NOT FOUND OR i.currency IS DISTINCT FROM p_currency THEN RAISE EXCEPTION 'invoice mismatch' USING ERRCODE='22023'; END IF;
 SELECT * INTO previous FROM platform.agent_payment_events WHERE event_id=p_event;
 IF FOUND THEN
  IF (previous.organization_id,previous.invoice_id,previous.kind,previous.currency,previous.amount)
   IS DISTINCT FROM (p_org,p_invoice,p_kind,p_currency,p_amount)
   THEN RAISE EXCEPTION 'event conflict' USING ERRCODE='23505'; END IF;
  RETURN false;
 END IF;
 IF (p_kind='capture' AND (p_amount<>i.amount OR i.captured_at IS NOT NULL))
    OR (p_kind='refund' AND p_amount>i.amount-i.refunded)
    OR (SELECT count(*) FROM platform.agent_payment_events WHERE invoice_id=i.id)>=100 THEN
  RAISE EXCEPTION 'invalid payment transition' USING ERRCODE='22023';
 END IF;
 INSERT INTO platform.agent_payment_events(event_id,organization_id,invoice_id,kind,amount,currency)
 VALUES(p_event,p_org,p_invoice,p_kind,p_amount,p_currency);
 IF p_kind='refund' THEN
  UPDATE platform.agent_invoices SET refunded=refunded+p_amount WHERE id=i.id;
 ELSE
  confirmed:=clock_timestamp();
  UPDATE platform.agent_invoices SET captured_at=confirmed WHERE id=i.id;
  IF i.refunded<i.amount THEN
   WITH periods AS (
    SELECT l.product_code,greatest(confirmed,(
     SELECT max(old.ends_at) FROM platform.agent_invoice_lines old JOIN platform.agent_invoices paid ON paid.id=old.invoice_id
     WHERE old.organization_id=p_org AND old.agent_id=l.agent_id AND paid.captured_at IS NOT NULL AND paid.refunded<paid.amount
     )) AS start_at FROM platform.agent_invoice_lines l WHERE l.invoice_id=i.id)
   UPDATE platform.agent_invoice_lines l SET starts_at=p.start_at,ends_at=((p.start_at AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC'
    FROM periods p WHERE l.invoice_id=i.id AND l.product_code=p.product_code;
  END IF;
 END IF;
 RETURN true;
END $$;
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
DROP FUNCTION platform.yoo_settle(bytea,text,text,text,bigint),platform.yoo_bind(bytea,uuid,uuid,text),
 platform.yoo_lookup(bytea,text),platform.yoo_issue(bytea,uuid,uuid,text[],text),platform.yoo_available(bytea,uuid),
 platform.agent_settle_verified(uuid,uuid,uuid,text,text,bigint);
DROP TABLE platform.yoo_payments,platform.yoo_admission;
DROP INDEX platform.one_pending_agent_invoice;
ALTER TABLE platform.agent_invoices DROP COLUMN cancelled_at;
CREATE UNIQUE INDEX one_pending_agent_invoice ON platform.agent_invoices(organization_id) WHERE captured_at IS NULL;
UPDATE platform.service_metadata SET version=55 WHERE singleton;
-- +goose StatementEnd
