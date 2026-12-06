-- +goose Up
ALTER TABLE platform.commercial_subscriptions
 ADD COLUMN agent_billing boolean NOT NULL DEFAULT false,
 ADD COLUMN auto_renew boolean NOT NULL DEFAULT false;

CREATE TABLE platform.agent_billing_prices (
 product_code text NOT NULL,
 version int NOT NULL CHECK (version>0),
 agent_id text NOT NULL,
 amount bigint NOT NULL CHECK (amount BETWEEN 1 AND 1000000000),
 PRIMARY KEY (product_code,version),
 UNIQUE (agent_id,version)
);
INSERT INTO platform.agent_billing_prices VALUES
 ('CUSTOMER_SUPPORT',1,'customer',299000),('SALES',1,'sales',299000),
 ('INVENTORY',1,'product_inventory',299000),('MARKETING',1,'marketing',299000),
 ('FINANCE',1,'finance',299000),('ANALYTICS',1,'analytics',299000),
 ('BUSINESS_MANAGER',1,'business_manager',299000);

CREATE TABLE platform.agent_invoices (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 organization_id uuid NOT NULL REFERENCES platform.commercial_subscriptions(organization_id),
 request_key uuid NOT NULL,
 actor_id uuid NOT NULL REFERENCES platform.users(id),
 amount bigint NOT NULL CHECK (amount>0),
 currency text NOT NULL DEFAULT 'RUB' CHECK (currency='RUB'),
 origin text NOT NULL DEFAULT 'owner' CHECK (origin IN ('owner','renewal')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 captured_at timestamptz,
 refunded bigint NOT NULL DEFAULT 0 CHECK (refunded BETWEEN 0 AND amount),
 UNIQUE (organization_id,id),
 UNIQUE (organization_id,request_key)
);
CREATE UNIQUE INDEX one_pending_agent_invoice ON platform.agent_invoices(organization_id) WHERE captured_at IS NULL;

CREATE TABLE platform.agent_invoice_lines (
 organization_id uuid NOT NULL,
 invoice_id uuid NOT NULL,
 product_code text NOT NULL,
 price_version int NOT NULL,
 agent_id text NOT NULL,
 amount bigint NOT NULL CHECK (amount>0),
 starts_at timestamptz,
 ends_at timestamptz,
 PRIMARY KEY (invoice_id,product_code),
 FOREIGN KEY (organization_id,invoice_id) REFERENCES platform.agent_invoices(organization_id,id),
 FOREIGN KEY (product_code,price_version) REFERENCES platform.agent_billing_prices(product_code,version),
 CHECK ((starts_at IS NULL AND ends_at IS NULL) OR (starts_at IS NOT NULL AND ends_at>starts_at))
);
CREATE INDEX agent_invoice_entitlement ON platform.agent_invoice_lines(organization_id,agent_id,ends_at);

CREATE TABLE platform.agent_payment_events (
 event_id uuid PRIMARY KEY,
 organization_id uuid NOT NULL,
 invoice_id uuid NOT NULL,
 kind text NOT NULL CHECK (kind IN ('capture','refund')),
 amount bigint NOT NULL CHECK (amount>0),
 currency text NOT NULL CHECK (currency='RUB'),
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY (organization_id,invoice_id) REFERENCES platform.agent_invoices(organization_id,id)
);
CREATE UNIQUE INDEX one_agent_invoice_capture ON platform.agent_payment_events(invoice_id) WHERE kind='capture';
CREATE TABLE platform.agent_payment_simulator (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 proof_hash bytea NOT NULL CHECK (octet_length(proof_hash)=32)
);

CREATE TABLE platform.agent_simulator_feed (
 event_id uuid PRIMARY KEY,
 organization_id uuid NOT NULL,
 invoice_id uuid NOT NULL,
 kind text NOT NULL CHECK (kind IN ('capture','refund')),
 currency text NOT NULL CHECK (currency='RUB'),
 amount bigint NOT NULL CHECK (amount>0),
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 processed_at timestamptz,
 rejected boolean NOT NULL DEFAULT false,
 FOREIGN KEY (organization_id,invoice_id) REFERENCES platform.agent_invoices(organization_id,id)
);
CREATE INDEX agent_simulator_pending ON platform.agent_simulator_feed(received_at,event_id) WHERE processed_at IS NULL;

-- +goose StatementBegin
DO $$ DECLARE name text; BEGIN
 FOREACH name IN ARRAY ARRAY['agent_billing_prices','agent_invoices','agent_invoice_lines','agent_payment_events','agent_payment_simulator','agent_simulator_feed'] LOOP
  EXECUTE format('ALTER TABLE platform.%I ENABLE ROW LEVEL SECURITY',name);
  EXECUTE format('ALTER TABLE platform.%I FORCE ROW LEVEL SECURITY',name);
  EXECUTE format('CREATE POLICY migration_owner ON platform.%I TO aba_migrator USING(true) WITH CHECK(true)',name);
 END LOOP;
END $$;

CREATE FUNCTION platform.agent_billing_owner(p_org uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT p_org::text IS NOT DISTINCT FROM current_setting('app.organization_id',true)
  AND platform.has_membership(p_org,true) AND platform.is_test_org(p_org)
$$;

CREATE FUNCTION platform.agent_checkout_enroll(p_org uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF NOT platform.agent_billing_owner(p_org) THEN RAISE EXCEPTION 'test organization owner required' USING ERRCODE='42501'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 INSERT INTO platform.commercial_subscriptions AS s(organization_id,plan_code,status,agent_billing)
  VALUES(p_org,'pilot','active',true)
  ON CONFLICT (organization_id) DO UPDATE SET agent_billing=true,version=s.version+1 WHERE NOT s.agent_billing;
END $$;
REVOKE ALL ON FUNCTION platform.agent_checkout_enroll(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_checkout_enroll(uuid) TO aba_app;

CREATE FUNCTION platform.agent_invoice_write(p_org uuid,p_key uuid,p_codes text[],p_actor uuid,p_origin text) RETURNS uuid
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
REVOKE ALL ON FUNCTION platform.agent_invoice_write(uuid,uuid,text[],uuid,text) FROM PUBLIC;

CREATE FUNCTION platform.agent_invoice_create(p_org uuid,p_key uuid,p_codes text[]) RETURNS uuid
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

CREATE FUNCTION platform.agent_billing_state(p_org uuid,p_invoice uuid DEFAULT NULL) RETURNS jsonb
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

CREATE FUNCTION platform.agent_billing_renewal(p_org uuid,p_enabled boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE previous boolean;
BEGIN
 IF NOT platform.agent_billing_owner(p_org) THEN RAISE EXCEPTION 'test organization owner required' USING ERRCODE='42501'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 SELECT auto_renew INTO previous FROM platform.commercial_subscriptions WHERE organization_id=p_org AND agent_billing;
 IF NOT FOUND THEN RAISE EXCEPTION 'subscription not found' USING ERRCODE='22023'; END IF;
 IF previous=p_enabled THEN RETURN; END IF;
 UPDATE platform.commercial_subscriptions SET auto_renew=p_enabled,version=version+1 WHERE organization_id=p_org;
 INSERT INTO platform.commercial_audit(organization_id,actor_id,old_settings,new_settings)
 VALUES(p_org,platform.current_user_id(),jsonb_build_object('auto_renew',previous),jsonb_build_object('auto_renew',p_enabled));
END $$;

CREATE FUNCTION platform.agent_payment_apply(p_proof bytea,p_event uuid,p_org uuid,p_invoice uuid,p_kind text,p_currency text,p_amount bigint)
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

CREATE FUNCTION platform.agent_renewal_products(p_org uuid,p_at timestamptz) RETURNS text[]
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT array_agg(product_code ORDER BY product_code)
 FROM (
  SELECT DISTINCT ON (l.product_code) l.product_code,l.ends_at,i.refunded,i.amount
  FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
  WHERE l.organization_id=p_org AND i.captured_at IS NOT NULL
  ORDER BY l.product_code,i.captured_at DESC,i.id DESC
 ) latest WHERE refunded<amount AND ends_at<=p_at
$$;

CREATE FUNCTION platform.agent_invoice_auto_renew() RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE org uuid; products text[]; actor uuid;
BEGIN
 SELECT s.organization_id INTO org FROM platform.commercial_subscriptions s JOIN platform.organizations o ON o.id=s.organization_id AND o.is_test
 WHERE s.agent_billing AND s.auto_renew AND s.status='active'
 AND NOT EXISTS (SELECT 1 FROM platform.agent_invoices i WHERE i.organization_id=s.organization_id AND i.captured_at IS NULL)
 AND platform.agent_renewal_products(s.organization_id,clock_timestamp()) IS NOT NULL
 ORDER BY s.organization_id LIMIT 1;
 IF NOT FOUND OR NOT pg_try_advisory_xact_lock(hashtextextended(org::text,8381)) THEN RETURN NULL; END IF;
 IF NOT EXISTS (SELECT 1 FROM platform.commercial_subscriptions s WHERE s.organization_id=org AND s.agent_billing AND s.auto_renew AND s.status='active')
 OR EXISTS (SELECT 1 FROM platform.agent_invoices i WHERE i.organization_id=org AND i.captured_at IS NULL) THEN RETURN NULL; END IF;
 SELECT m.user_id INTO actor FROM platform.organization_members m WHERE m.organization_id=org AND m.role='owner'
 ORDER BY m.user_id LIMIT 1;
 products:=platform.agent_renewal_products(org,clock_timestamp());
 IF actor IS NULL OR products IS NULL THEN RETURN NULL; END IF;
 RETURN platform.agent_invoice_write(org,gen_random_uuid(),products,actor,'renewal');
END $$;
REVOKE ALL ON FUNCTION platform.agent_renewal_products(uuid,timestamptz),platform.agent_invoice_auto_renew() FROM PUBLIC;

CREATE FUNCTION platform.agent_payment_poll(p_proof bytea) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE e platform.agent_simulator_feed; invalid boolean:=false;
BEGIN
 IF octet_length(p_proof) IS DISTINCT FROM 32 OR NOT EXISTS(
  SELECT 1 FROM platform.agent_payment_simulator WHERE singleton AND proof_hash=sha256(p_proof)) THEN
  RAISE EXCEPTION 'simulator proof required' USING ERRCODE='42501';
 END IF;
 SELECT * INTO e FROM platform.agent_simulator_feed WHERE processed_at IS NULL
  ORDER BY received_at,event_id LIMIT 1 FOR UPDATE SKIP LOCKED;
 IF NOT FOUND THEN RETURN platform.agent_invoice_auto_renew() IS NOT NULL; END IF;
 BEGIN
  PERFORM platform.agent_payment_apply(p_proof,e.event_id,e.organization_id,e.invoice_id,e.kind,e.currency,e.amount);
 EXCEPTION WHEN invalid_parameter_value OR unique_violation THEN invalid:=true;
 END;
 UPDATE platform.agent_simulator_feed SET processed_at=clock_timestamp(),rejected=invalid WHERE event_id=e.event_id;
 RETURN true;
END $$;
REVOKE ALL ON FUNCTION platform.agent_payment_poll(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_payment_poll(bytea) TO aba_app;

REVOKE ALL ON FUNCTION platform.agent_billing_owner(uuid),platform.agent_invoice_create(uuid,uuid,text[]),
 platform.agent_billing_state(uuid,uuid),platform.agent_billing_renewal(uuid,boolean),
 platform.agent_payment_apply(bytea,uuid,uuid,uuid,text,text,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_invoice_create(uuid,uuid,text[]),platform.agent_billing_state(uuid,uuid),
 platform.agent_billing_renewal(uuid,boolean),platform.agent_payment_apply(bytea,uuid,uuid,uuid,text,text,bigint) TO aba_app;

CREATE TABLE platform.agent_pilot_access (
 organization_id uuid NOT NULL REFERENCES platform.commercial_subscriptions(organization_id),
 agent_id text NOT NULL,
 expires_at timestamptz NOT NULL,
 PRIMARY KEY (organization_id,agent_id)
);
ALTER TABLE platform.agent_pilot_access ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.agent_pilot_access FORCE ROW LEVEL SECURITY;
CREATE POLICY migration_owner ON platform.agent_pilot_access TO aba_migrator USING(true) WITH CHECK(true);

CREATE FUNCTION platform.agent_pilot_set(p_org uuid,p_agent text,p_until timestamptz) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE before_at timestamptz;
BEGIN
 IF NOT platform.agent_billing_owner(p_org) OR NOT platform.commercial_admin(p_org) THEN
  RAISE EXCEPTION 'commercial admin required' USING ERRCODE='42501';
 END IF;
 IF NOT EXISTS(SELECT 1 FROM platform.agent_billing_prices WHERE agent_id=p_agent)
   OR (p_until IS NOT NULL AND (p_until<=clock_timestamp() OR p_until>clock_timestamp()+interval '30 days')) THEN
  RAISE EXCEPTION 'invalid pilot access' USING ERRCODE='22023';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 PERFORM platform.agent_checkout_enroll(p_org);
 SELECT expires_at INTO before_at FROM platform.agent_pilot_access WHERE organization_id=p_org AND agent_id=p_agent;
 IF before_at IS NOT DISTINCT FROM p_until THEN RETURN; END IF;
 IF p_until IS NULL THEN
  DELETE FROM platform.agent_pilot_access WHERE organization_id=p_org AND agent_id=p_agent;
 ELSE
  INSERT INTO platform.agent_pilot_access(organization_id,agent_id,expires_at) VALUES(p_org,p_agent,p_until)
  ON CONFLICT (organization_id,agent_id) DO UPDATE SET expires_at=excluded.expires_at;
 END IF;
 INSERT INTO platform.commercial_audit(organization_id,actor_id,old_settings,new_settings)
 VALUES(p_org,platform.current_user_id(),jsonb_build_object('pilot_agent',p_agent,'expires_at',before_at),
  jsonb_build_object('pilot_agent',p_agent,'expires_at',p_until));
END $$;

CREATE FUNCTION platform.agent_billing_allowed(p_org uuid,p_agent text,p_parent uuid,p_at timestamptz) RETURNS boolean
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

CREATE FUNCTION platform.agent_customer_reply_allowed(p_org uuid,p_conv uuid) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT (
  platform.has_membership(p_org,true) OR platform.channel_scope(p_org,p_conv) OR platform.telegram_scope(p_org,p_conv)) THEN
  RETURN false;
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 RETURN platform.agent_billing_allowed(p_org,'customer',NULL,clock_timestamp());
END $$;
REVOKE ALL ON FUNCTION platform.agent_customer_reply_allowed(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_customer_reply_allowed(uuid,uuid) TO aba_app;

CREATE FUNCTION platform.enforce_agent_entitlement() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.status NOT IN ('pending','queued','waiting_approval','completed') THEN RETURN NEW; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(NEW.organization_id::text,8381));
 IF NOT platform.agent_billing_allowed(NEW.organization_id,NEW.agent_id,NEW.parent_id,clock_timestamp()) THEN
  RAISE EXCEPTION 'agent entitlement required' USING ERRCODE='P4L01',DETAIL='entitlement';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER agent_entitlement BEFORE INSERT OR UPDATE OF status ON platform.agent_tasks
 FOR EACH ROW EXECUTE FUNCTION platform.enforce_agent_entitlement();
REVOKE ALL ON FUNCTION platform.agent_pilot_set(uuid,text,timestamptz),platform.agent_billing_allowed(uuid,text,uuid,timestamptz),
 platform.enforce_agent_entitlement() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_pilot_set(uuid,text,timestamptz) TO aba_app;

CREATE OR REPLACE FUNCTION platform.agent_claim(p_proof bytea,p_lease uuid) RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE q platform.channel_inbox; t platform.agent_tasks; ex uuid:=gen_random_uuid(); previous_execution uuid; apr uuid; reason text; terminal text;
BEGIN
 IF p_lease IS NULL OR octet_length(p_proof) IS DISTINCT FROM 32 THEN RETURN NULL; END IF;
 -- Expire at most one unapproved request per tick, with audit in the same transaction.
 SELECT a.id,a.task_id INTO apr,t.id FROM platform.agent_approvals a JOIN platform.agent_tasks x ON x.id=a.task_id AND x.organization_id=a.organization_id
 WHERE a.status='pending' AND a.expires_at<=clock_timestamp() AND x.worker_hash=sha256(p_proof)
 ORDER BY a.expires_at LIMIT 1 FOR UPDATE OF a SKIP LOCKED;
 IF apr IS NOT NULL THEN
  UPDATE platform.agent_tasks SET status='expired',completed_at=clock_timestamp(),error_code='expired' WHERE id=t.id AND status='waiting_approval' RETURNING * INTO t;
  IF FOUND THEN
   UPDATE platform.agent_approvals SET status='expired' WHERE id=apr;
   INSERT INTO platform.agent_audit(organization_id,task_id,approval_id,agent_id,action,result)
   VALUES(t.organization_id,t.id,apr,t.agent_id,'approval.expire','expired');
  END IF;
 END IF;
 SELECT x.* INTO q FROM platform.channel_inbox x JOIN platform.agent_tasks j ON j.id=x.agent_task_id AND j.organization_id=x.organization_id
 WHERE j.worker_hash=sha256(p_proof)
 AND (j.deadline<=clock_timestamp() OR NOT EXISTS(SELECT 1 FROM platform.agent_tasks c WHERE c.organization_id=j.organization_id AND c.parent_id=j.id AND c.status IN ('pending','queued','running','waiting_approval')))
 AND ((x.status='pending' AND x.available_at<=clock_timestamp()) OR (x.status='processing' AND x.lease_until<=clock_timestamp()))
 ORDER BY j.priority DESC,x.available_at,x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF NOT FOUND THEN RETURN NULL; END IF;
 SELECT * INTO t FROM platform.agent_tasks WHERE id=q.agent_task_id AND organization_id=q.organization_id FOR UPDATE;
 UPDATE platform.agent_executions SET status='interrupted',error_code='interrupted',completed_at=clock_timestamp()
 WHERE task_id=t.id AND status='running' RETURNING id INTO previous_execution;
 IF previous_execution IS NOT NULL THEN
  INSERT INTO platform.agent_audit(organization_id,task_id,execution_id,actor_id,agent_id,action,result,error_code)
  VALUES(t.organization_id,t.id,previous_execution,t.initiator,t.agent_id,'task.interrupt','interrupted','interrupted');
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(t.organization_id::text,8381));
 apr:=NULL;
 IF t.agent_id='marketing' AND t.action NOT IN ('delegation.workshop_marketing','daily_review') THEN
  SELECT id INTO apr FROM platform.agent_approvals WHERE task_id=t.id AND status='approved' AND expires_at>clock_timestamp()
  AND parameters_hash=encode(sha256(convert_to('{"action":"draft"}','UTF8')),'hex');
 END IF;
 IF t.deadline<=clock_timestamp() THEN reason:='expired'; terminal:='expired';
 ELSIF NOT platform.agent_billing_allowed(t.organization_id,t.agent_id,t.parent_id,clock_timestamp()) THEN reason:='denied';terminal:='cancelled';
 ELSIF q.attempts>=3 THEN reason:='interrupted';terminal:='failed';
 ELSIF (t.agent_id='marketing' AND t.action NOT IN ('delegation.workshop_marketing','daily_review') AND apr IS NULL) OR NOT EXISTS(
  SELECT 1 FROM platform.organization_members m JOIN platform.organizations o ON o.id=m.organization_id
  WHERE m.organization_id=t.organization_id AND m.user_id=t.initiator AND m.role='owner' AND ((o.is_test AND t.action NOT IN ('workshop_inspect','workshop_reserve','workshop_release','workshop_consume')) OR platform.workshop_task_allowed(t.organization_id,t.id,t.action)))
 THEN reason:='denied';terminal:='cancelled'; END IF;
 IF terminal IS NOT NULL THEN
  UPDATE platform.channel_inbox SET status='failed',agent_lease=NULL,lease_until=NULL WHERE id=q.id;
  UPDATE platform.agent_tasks SET status=terminal,completed_at=clock_timestamp(),error_code=reason WHERE id=t.id;
  UPDATE platform.agent_approvals SET status=CASE WHEN terminal='expired' THEN 'expired' ELSE 'execution_failed' END WHERE task_id=t.id AND status='approved' RETURNING id INTO apr;
  INSERT INTO platform.agent_audit(organization_id,task_id,approval_id,agent_id,action,result,error_code)
  VALUES(t.organization_id,t.id,apr,t.agent_id,'task.recover',terminal,reason);
  RETURN NULL;
 END IF;
 UPDATE platform.channel_inbox SET status='processing',agent_lease=p_lease,lease_until=least(t.deadline,clock_timestamp()+interval '30 seconds'),attempts=attempts+1 WHERE id=q.id;
 UPDATE platform.agent_tasks SET status='running',started_at=coalesce(started_at,clock_timestamp()),retry_count=q.attempts WHERE id=t.id;
 INSERT INTO platform.agent_executions(id,organization_id,task_id,agent_version,attempt,status)
 VALUES(ex,t.organization_id,t.id,'v1',q.attempts+1,'running');
 INSERT INTO platform.agent_audit(organization_id,task_id,execution_id,approval_id,actor_id,agent_id,action,result)
 VALUES(t.organization_id,t.id,ex,apr,t.initiator,t.agent_id,'task.claim','running');
 RETURN jsonb_build_object('ID',t.id,'OrganizationID',t.organization_id,'Initiator',t.initiator,'AgentID',t.agent_id,
  'LegacyBusinessType',(SELECT business_type FROM platform.organizations WHERE id=t.organization_id),'Action',t.action,'ParentAction',(SELECT action FROM platform.agent_tasks WHERE organization_id=t.organization_id AND id=t.parent_id),'CorrelationID',t.correlation_id,'VariantID',t.variant_id,'ConversationID',t.conversation_id,'ExecutionID',ex,'Deadline',t.deadline);
END $$;
CREATE OR REPLACE FUNCTION platform.agent_lease_task(p_id uuid,p_lease uuid) RETURNS platform.agent_tasks
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT t FROM platform.agent_tasks t JOIN platform.channel_inbox q ON q.agent_task_id=t.id AND q.organization_id=t.organization_id
 JOIN platform.organization_members m ON m.organization_id=t.organization_id AND m.user_id=t.initiator AND m.role='owner'
 JOIN platform.organizations o ON o.id=t.organization_id AND ((o.is_test AND t.action NOT IN ('workshop_inspect','workshop_reserve','workshop_release','workshop_consume')) OR platform.workshop_task_allowed(t.organization_id,t.id,t.action))
 WHERE t.id=p_id AND t.status='running' AND q.agent_lease=p_lease AND q.status='processing'
 AND q.lease_until>clock_timestamp() AND t.deadline>clock_timestamp()
 AND platform.agent_billing_allowed(t.organization_id,t.agent_id,t.parent_id,clock_timestamp())
 AND (t.agent_id<>'marketing' OR t.action IN ('delegation.workshop_marketing','daily_review') OR EXISTS(SELECT 1 FROM platform.agent_approvals a WHERE a.task_id=t.id AND a.status='approved' AND a.expires_at>clock_timestamp()
 AND a.parameters_hash=encode(sha256(convert_to('{"action":"draft"}','UTF8')),'hex')))
$$;
CREATE OR REPLACE FUNCTION platform.telegram_prepare_send(p_cap uuid,p_worker bytea,p_mode text,p_allowed bigint[]) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE integration uuid; key bigint; valid boolean; BEGIN
 SELECT i.id INTO integration FROM platform.telegram_outbox q JOIN platform.telegram_integrations i ON i.id=q.integration_id WHERE q.capability=p_cap AND q.status='sending' AND i.worker_hash=sha256(p_worker);
 IF integration IS NULL THEN RETURN NULL;END IF;
 key=hashtextextended('telegram-send:'||integration::text,0);
 PERFORM pg_advisory_lock(key);
 SELECT EXISTS(SELECT 1 FROM platform.telegram_outbox q JOIN platform.telegram_integrations i ON i.id=q.integration_id JOIN platform.conversations c ON c.organization_id=q.organization_id AND c.id=q.conversation_id LEFT JOIN platform.messages m ON m.id::text=q.message_key AND m.organization_id=q.organization_id AND m.conversation_id=q.conversation_id
 WHERE q.capability=p_cap AND q.status='sending' AND q.lease_until>clock_timestamp() AND i.active AND i.mode=p_mode AND i.worker_hash=sha256(p_worker) AND EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=i.organization_id AND o.is_test)
 AND (p_mode='mock' AND p_allowed IS NULL OR q.chat_id=ANY(p_allowed))
 AND (p_mode='mock' OR EXISTS(SELECT 1 FROM platform.ai_settings s WHERE s.organization_id=q.organization_id AND s.telegram_sending_enabled))
 AND c.status='open' AND c.expires_at>clock_timestamp()
 AND (m.role='staff' OR q.booking_order_id IS NOT NULL OR platform.agent_billing_allowed(q.organization_id,'customer',NULL,clock_timestamp()))
 AND (m.role='staff' OR m.data->>'handoff_notice'='true' OR (c.control_mode='agent' AND coalesce((SELECT auto_enabled FROM platform.ai_settings s WHERE s.organization_id=q.organization_id),true)))) INTO valid;
 IF NOT valid THEN
 UPDATE platform.telegram_outbox SET status='cancelled',capability=NULL,lease_until=NULL WHERE capability=p_cap AND status='sending';
 PERFORM pg_advisory_unlock(key);RETURN NULL;
 END IF;
 RETURN key;
EXCEPTION WHEN OTHERS THEN
 -- Prevent session-lock leakage even when a statement timeout is caught.
 IF key IS NOT NULL THEN PERFORM pg_advisory_unlock(key);END IF;
 RAISE;
END $$;

CREATE OR REPLACE FUNCTION platform.channel_admit_send(p_cap uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ SELECT EXISTS(SELECT 1 FROM platform.channel_outbox x JOIN platform.channel_integrations i ON i.id=x.integration_id JOIN platform.channel_principals p ON p.conversation_id=x.conversation_id JOIN platform.conversations c ON c.id=x.conversation_id WHERE x.capability=p_cap AND x.status='sending' AND x.lease_until>now()+interval '6 seconds' AND i.active AND i.sending_enabled AND i.mode='mock' AND p.window_until>now() AND c.status='open' AND c.expires_at>now() AND (x.role='staff' OR (c.control_mode='agent' AND platform.agent_billing_allowed(x.organization_id,'customer',NULL,clock_timestamp())))) $$;

UPDATE platform.service_metadata SET version=42 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.agent_invoices) OR EXISTS(SELECT 1 FROM platform.agent_payment_simulator)
  OR EXISTS(SELECT 1 FROM platform.commercial_subscriptions WHERE agent_billing) THEN
  RAISE EXCEPTION 'rollback refused: preserve billing records and simulator binding';
 END IF;
END $$;
CREATE OR REPLACE FUNCTION platform.agent_claim(p_proof bytea,p_lease uuid) RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE q platform.channel_inbox; t platform.agent_tasks; ex uuid:=gen_random_uuid(); previous_execution uuid; apr uuid; reason text; terminal text;
BEGIN
 IF p_lease IS NULL OR octet_length(p_proof) IS DISTINCT FROM 32 THEN RETURN NULL; END IF;
 -- Expire at most one unapproved request per tick, with audit in the same transaction.
 SELECT a.id,a.task_id INTO apr,t.id FROM platform.agent_approvals a JOIN platform.agent_tasks x ON x.id=a.task_id AND x.organization_id=a.organization_id
 WHERE a.status='pending' AND a.expires_at<=clock_timestamp() AND x.worker_hash=sha256(p_proof)
 ORDER BY a.expires_at LIMIT 1 FOR UPDATE OF a SKIP LOCKED;
 IF apr IS NOT NULL THEN
  UPDATE platform.agent_tasks SET status='expired',completed_at=clock_timestamp(),error_code='expired' WHERE id=t.id AND status='waiting_approval' RETURNING * INTO t;
  IF FOUND THEN
   UPDATE platform.agent_approvals SET status='expired' WHERE id=apr;
   INSERT INTO platform.agent_audit(organization_id,task_id,approval_id,agent_id,action,result)
   VALUES(t.organization_id,t.id,apr,t.agent_id,'approval.expire','expired');
  END IF;
 END IF;
 SELECT x.* INTO q FROM platform.channel_inbox x JOIN platform.agent_tasks j ON j.id=x.agent_task_id AND j.organization_id=x.organization_id
 WHERE j.worker_hash=sha256(p_proof)
 AND (j.deadline<=clock_timestamp() OR NOT EXISTS(SELECT 1 FROM platform.agent_tasks c WHERE c.organization_id=j.organization_id AND c.parent_id=j.id AND c.status IN ('pending','queued','running','waiting_approval')))
 AND ((x.status='pending' AND x.available_at<=clock_timestamp()) OR (x.status='processing' AND x.lease_until<=clock_timestamp()))
 ORDER BY j.priority DESC,x.available_at,x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF NOT FOUND THEN RETURN NULL; END IF;
 SELECT * INTO t FROM platform.agent_tasks WHERE id=q.agent_task_id AND organization_id=q.organization_id FOR UPDATE;
 UPDATE platform.agent_executions SET status='interrupted',error_code='interrupted',completed_at=clock_timestamp()
 WHERE task_id=t.id AND status='running' RETURNING id INTO previous_execution;
 IF previous_execution IS NOT NULL THEN
  INSERT INTO platform.agent_audit(organization_id,task_id,execution_id,actor_id,agent_id,action,result,error_code)
  VALUES(t.organization_id,t.id,previous_execution,t.initiator,t.agent_id,'task.interrupt','interrupted','interrupted');
 END IF;
 apr:=NULL;
 IF t.agent_id='marketing' AND t.action NOT IN ('delegation.workshop_marketing','daily_review') THEN
  SELECT id INTO apr FROM platform.agent_approvals WHERE task_id=t.id AND status='approved' AND expires_at>clock_timestamp()
  AND parameters_hash=encode(sha256(convert_to('{"action":"draft"}','UTF8')),'hex');
 END IF;
 IF t.deadline<=clock_timestamp() THEN reason:='expired'; terminal:='expired';
 ELSIF q.attempts>=3 THEN reason:='interrupted';terminal:='failed';
 ELSIF (t.agent_id='marketing' AND t.action NOT IN ('delegation.workshop_marketing','daily_review') AND apr IS NULL) OR NOT EXISTS(
  SELECT 1 FROM platform.organization_members m JOIN platform.organizations o ON o.id=m.organization_id
  WHERE m.organization_id=t.organization_id AND m.user_id=t.initiator AND m.role='owner' AND ((o.is_test AND t.action NOT IN ('workshop_inspect','workshop_reserve','workshop_release','workshop_consume')) OR platform.workshop_task_allowed(t.organization_id,t.id,t.action)))
 THEN reason:='denied';terminal:='cancelled'; END IF;
 IF terminal IS NOT NULL THEN
  UPDATE platform.channel_inbox SET status='failed',agent_lease=NULL,lease_until=NULL WHERE id=q.id;
  UPDATE platform.agent_tasks SET status=terminal,completed_at=clock_timestamp(),error_code=reason WHERE id=t.id;
  UPDATE platform.agent_approvals SET status=CASE WHEN terminal='expired' THEN 'expired' ELSE 'execution_failed' END WHERE task_id=t.id AND status='approved' RETURNING id INTO apr;
  INSERT INTO platform.agent_audit(organization_id,task_id,approval_id,agent_id,action,result,error_code)
  VALUES(t.organization_id,t.id,apr,t.agent_id,'task.recover',terminal,reason);
  RETURN NULL;
 END IF;
 UPDATE platform.channel_inbox SET status='processing',agent_lease=p_lease,lease_until=least(t.deadline,clock_timestamp()+interval '30 seconds'),attempts=attempts+1 WHERE id=q.id;
 UPDATE platform.agent_tasks SET status='running',started_at=coalesce(started_at,clock_timestamp()),retry_count=q.attempts WHERE id=t.id;
 INSERT INTO platform.agent_executions(id,organization_id,task_id,agent_version,attempt,status)
 VALUES(ex,t.organization_id,t.id,'v1',q.attempts+1,'running');
 INSERT INTO platform.agent_audit(organization_id,task_id,execution_id,approval_id,actor_id,agent_id,action,result)
 VALUES(t.organization_id,t.id,ex,apr,t.initiator,t.agent_id,'task.claim','running');
 RETURN jsonb_build_object('ID',t.id,'OrganizationID',t.organization_id,'Initiator',t.initiator,'AgentID',t.agent_id,
  'LegacyBusinessType',(SELECT business_type FROM platform.organizations WHERE id=t.organization_id),'Action',t.action,'ParentAction',(SELECT action FROM platform.agent_tasks WHERE organization_id=t.organization_id AND id=t.parent_id),'CorrelationID',t.correlation_id,'VariantID',t.variant_id,'ConversationID',t.conversation_id,'ExecutionID',ex,'Deadline',t.deadline);
END $$;
CREATE OR REPLACE FUNCTION platform.agent_lease_task(p_id uuid,p_lease uuid) RETURNS platform.agent_tasks
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT t FROM platform.agent_tasks t JOIN platform.channel_inbox q ON q.agent_task_id=t.id AND q.organization_id=t.organization_id
 JOIN platform.organization_members m ON m.organization_id=t.organization_id AND m.user_id=t.initiator AND m.role='owner'
 JOIN platform.organizations o ON o.id=t.organization_id AND ((o.is_test AND t.action NOT IN ('workshop_inspect','workshop_reserve','workshop_release','workshop_consume')) OR platform.workshop_task_allowed(t.organization_id,t.id,t.action))
 WHERE t.id=p_id AND t.status='running' AND q.agent_lease=p_lease AND q.status='processing'
 AND q.lease_until>clock_timestamp() AND t.deadline>clock_timestamp()
 AND (t.agent_id<>'marketing' OR t.action IN ('delegation.workshop_marketing','daily_review') OR EXISTS(SELECT 1 FROM platform.agent_approvals a WHERE a.task_id=t.id AND a.status='approved' AND a.expires_at>clock_timestamp()
 AND a.parameters_hash=encode(sha256(convert_to('{"action":"draft"}','UTF8')),'hex')))
$$;
CREATE OR REPLACE FUNCTION platform.telegram_prepare_send(p_cap uuid,p_worker bytea,p_mode text,p_allowed bigint[]) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE integration uuid; key bigint; valid boolean; BEGIN
 SELECT i.id INTO integration FROM platform.telegram_outbox q JOIN platform.telegram_integrations i ON i.id=q.integration_id WHERE q.capability=p_cap AND q.status='sending' AND i.worker_hash=sha256(p_worker);
 IF integration IS NULL THEN RETURN NULL;END IF;
 key=hashtextextended('telegram-send:'||integration::text,0);
 PERFORM pg_advisory_lock(key);
 SELECT EXISTS(SELECT 1 FROM platform.telegram_outbox q JOIN platform.telegram_integrations i ON i.id=q.integration_id JOIN platform.conversations c ON c.organization_id=q.organization_id AND c.id=q.conversation_id LEFT JOIN platform.messages m ON m.id::text=q.message_key AND m.organization_id=q.organization_id AND m.conversation_id=q.conversation_id
 WHERE q.capability=p_cap AND q.status='sending' AND q.lease_until>clock_timestamp() AND i.active AND i.mode=p_mode AND i.worker_hash=sha256(p_worker) AND EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=i.organization_id AND o.is_test)
 AND (p_mode='mock' AND p_allowed IS NULL OR q.chat_id=ANY(p_allowed))
 AND (p_mode='mock' OR EXISTS(SELECT 1 FROM platform.ai_settings s WHERE s.organization_id=q.organization_id AND s.telegram_sending_enabled))
 AND c.status='open' AND c.expires_at>clock_timestamp()
 AND (m.role='staff' OR m.data->>'handoff_notice'='true' OR (c.control_mode='agent' AND coalesce((SELECT auto_enabled FROM platform.ai_settings s WHERE s.organization_id=q.organization_id),true)))) INTO valid;
 IF NOT valid THEN
 UPDATE platform.telegram_outbox SET status='cancelled',capability=NULL,lease_until=NULL WHERE capability=p_cap AND status='sending';
 PERFORM pg_advisory_unlock(key);RETURN NULL;
 END IF;
 RETURN key;
EXCEPTION WHEN OTHERS THEN
 -- Prevent session-lock leakage even when a statement timeout is caught.
 IF key IS NOT NULL THEN PERFORM pg_advisory_unlock(key);END IF;
 RAISE;
END $$;

CREATE OR REPLACE FUNCTION platform.channel_admit_send(p_cap uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ SELECT EXISTS(SELECT 1 FROM platform.channel_outbox x JOIN platform.channel_integrations i ON i.id=x.integration_id JOIN platform.channel_principals p ON p.conversation_id=x.conversation_id JOIN platform.conversations c ON c.id=x.conversation_id WHERE x.capability=p_cap AND x.status='sending' AND x.lease_until>now()+interval '6 seconds' AND i.active AND i.sending_enabled AND i.mode='mock' AND p.window_until>now() AND c.status='open' AND c.expires_at>now() AND (x.role='staff' OR c.control_mode='agent')) $$;

DROP TRIGGER agent_entitlement ON platform.agent_tasks;
DROP FUNCTION platform.agent_customer_reply_allowed(uuid,uuid),platform.enforce_agent_entitlement(),platform.agent_billing_allowed(uuid,text,uuid,timestamptz),platform.agent_pilot_set(uuid,text,timestamptz);
DROP TABLE platform.agent_pilot_access;
DROP FUNCTION platform.agent_payment_poll(bytea),platform.agent_invoice_auto_renew(),platform.agent_renewal_products(uuid,timestamptz);
DROP FUNCTION platform.agent_payment_apply(bytea,uuid,uuid,uuid,text,text,bigint),platform.agent_billing_renewal(uuid,boolean),
 platform.agent_billing_state(uuid,uuid),platform.agent_invoice_create(uuid,uuid,text[]),platform.agent_invoice_write(uuid,uuid,text[],uuid,text),platform.agent_checkout_enroll(uuid),platform.agent_billing_owner(uuid);
DROP TABLE platform.agent_simulator_feed,platform.agent_payment_events,platform.agent_invoice_lines,platform.agent_invoices,platform.agent_billing_prices,platform.agent_payment_simulator;
ALTER TABLE platform.commercial_subscriptions DROP COLUMN auto_renew,DROP COLUMN agent_billing;
UPDATE platform.service_metadata SET version=41 WHERE singleton;
-- +goose StatementEnd
