-- +goose Up
-- +goose StatementBegin
-- Approval is bound to the exact Meta account, tenant and Graph version.
-- No application role may create or extend an approval.
CREATE TABLE platform.wa_live_approval (
 organization_id uuid PRIMARY KEY REFERENCES platform.organizations(id),
 app_id text NOT NULL, business_id text NOT NULL, phone_id text NOT NULL UNIQUE,
 graph_version text NOT NULL, legal_version text NOT NULL REFERENCES platform.legal_editions(version),
 evidence_reference text NOT NULL CHECK(evidence_reference ~ '^ticket:[A-Za-z0-9_-]{8,80}$'),
 expires_at timestamptz NOT NULL CHECK(isfinite(expires_at)),
 enabled boolean NOT NULL DEFAULT false
);
ALTER TABLE platform.wa_live_approval ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.wa_live_approval FORCE ROW LEVEL SECURITY;
CREATE POLICY migration_owner ON platform.wa_live_approval TO aba_migrator USING(true) WITH CHECK(true);
REVOKE ALL ON platform.wa_live_approval FROM PUBLIC,aba_app;
ALTER TABLE platform.channel_integrations DROP CONSTRAINT channel_integrations_mode_check;
ALTER TABLE platform.channel_integrations ADD CONSTRAINT channel_integrations_mode_check
 CHECK(mode='mock' OR (mode='live' AND channel='whatsapp'));
ALTER TABLE platform.conversations DROP CONSTRAINT conversations_is_test_check;
ALTER TABLE platform.conversations ADD CONSTRAINT conversations_is_test_check
 CHECK(is_test OR (channel IN ('telegram','whatsapp') AND created_by IS NULL));

CREATE FUNCTION platform.wa_account_approved(p_org uuid,p_app text,p_business text,p_phone text,p_version text)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.wa_live_approval a
 JOIN platform.organizations o ON o.id=a.organization_id
 JOIN platform.active_legal e ON e.version=a.legal_version
 JOIN platform.commercial_subscriptions s ON s.organization_id=o.id
 WHERE a.organization_id=p_org AND NOT o.is_test AND a.enabled AND a.expires_at>statement_timestamp()
 AND (a.app_id,a.business_id,a.phone_id,a.graph_version)=(p_app,p_business,p_phone,p_version)
 AND s.agent_billing AND s.status='active'
 AND platform.agent_billing_allowed(p_org,'customer',NULL,statement_timestamp())
 AND EXISTS(SELECT 1 FROM platform.knowledge_entries k WHERE k.organization_id=p_org AND k.status='approved'))
$$;
REVOKE ALL ON FUNCTION platform.wa_account_approved(uuid,text,text,text,text) FROM PUBLIC;

CREATE FUNCTION platform.channel_admitted(p_id uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.channel_integrations i JOIN platform.organizations o ON o.id=i.organization_id
 WHERE i.id=p_id AND i.active AND ((o.is_test AND i.mode='mock') OR
 (i.channel='whatsapp' AND i.mode='live' AND platform.wa_account_approved(i.organization_id,i.app_id,i.business_id,i.phone_id,i.graph_version))))
$$;
REVOKE ALL ON FUNCTION platform.channel_admitted(uuid) FROM PUBLIC;

CREATE FUNCTION platform.wa_connect_live(p_id uuid,p_org uuid,p_app text,p_business text,p_phone text,
 p_version text,p_cipher bytea,p_proof bytea,p_window integer,p_days integer) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT platform.has_membership(p_org,true)
 OR NOT platform.wa_account_approved(p_org,p_app,p_business,p_phone,p_version) THEN
  RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';
 END IF;
 IF p_app !~ '^[0-9]{1,20}$' OR p_business !~ '^[0-9]{1,20}$' OR p_phone !~ '^[0-9]{1,20}$'
 OR p_version !~ '^v[0-9]{1,3}\.[0-9]{1,2}$' OR octet_length(p_cipher) NOT BETWEEN 28 AND 8192
 OR octet_length(p_proof)<>32 THEN RAISE EXCEPTION 'invalid configuration' USING ERRCODE='23514'; END IF;
 INSERT INTO platform.channel_integrations(id,organization_id,mode,app_id,business_id,phone_id,graph_version,
 secret_cipher,worker_hash,window_seconds,retention_days)
 VALUES(p_id,p_org,'live',p_app,p_business,p_phone,p_version,p_cipher,p_proof,p_window,p_days);
END $$;
REVOKE ALL ON FUNCTION platform.wa_connect_live(uuid,uuid,text,text,text,text,bytea,bytea,integer,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.wa_connect_live(uuid,uuid,text,text,text,text,bytea,bytea,integer,integer) TO aba_app;

CREATE FUNCTION platform.wa_budget_admitted(p_proof bytea,p_id uuid,p_platform bigint,p_org bigint)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.channel_integrations i
 JOIN platform.wa_budgets b ON b.organization_id=i.organization_id
 JOIN platform.wa_platform_budget g ON g.singleton
 WHERE i.id=p_id AND i.mode='live' AND i.worker_hash=sha256(p_proof) AND platform.channel_admitted(i.id)
 AND NOT b.synthetic AND NOT g.synthetic AND b.enabled AND NOT b.kill
 AND b.limit_amount BETWEEN 1 AND p_org AND g.limit_amount BETWEEN 1 AND p_platform)
$$;
REVOKE ALL ON FUNCTION platform.wa_budget_admitted(bytea,uuid,bigint,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.wa_budget_admitted(bytea,uuid,bigint,bigint) TO aba_app;

CREATE OR REPLACE FUNCTION platform.telegram_connect(p_id uuid,p_org uuid,p_bot bigint,p_name text,p_username text,p_cipher bytea,p_hash bytea,p_worker_hash bytea,p_mode text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ BEGIN
 IF p_mode NOT IN ('mock','live') THEN RAISE EXCEPTION 'invalid integration mode';END IF;
 IF NOT (p_org::text=current_setting('app.organization_id',true) AND platform.has_membership(p_org,true) AND (platform.is_test_org(p_org) OR (p_mode='live' AND platform.customer_pilot_active(p_org)))) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended('telegram-config:'||p_org::text,0));
 IF EXISTS(SELECT 1 FROM platform.telegram_integrations WHERE organization_id=p_org AND bot_id<>p_bot) THEN RAISE EXCEPTION 'bot replacement' USING ERRCODE='23505';END IF;
 INSERT INTO platform.telegram_integrations(id,organization_id,bot_id,name,username,token_cipher,webhook_hash,worker_hash,mode,webhook_state) VALUES(p_id,p_org,p_bot,p_name,p_username,p_cipher,p_hash,p_worker_hash,p_mode,CASE WHEN p_mode='mock' THEN 'synthetic_only' ELSE 'not_set' END) ON CONFLICT(organization_id) DO UPDATE SET active=true,mode=excluded.mode,webhook_state=excluded.webhook_state,last_error=NULL,worker_hash=excluded.worker_hash,token_cipher=excluded.token_cipher,webhook_hash=excluded.webhook_hash,updated_at=now();END $$;

CREATE OR REPLACE FUNCTION platform.telegram_save_webhook(p_org uuid,p_hash bytea,p_cipher bytea,p_state text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT platform.has_membership(p_org,true) OR NOT (platform.is_test_org(p_org) OR platform.customer_pilot_active(p_org)) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 IF p_state NOT IN ('configured','disabled') THEN RAISE EXCEPTION 'invalid webhook state';END IF;
 UPDATE platform.telegram_integrations SET webhook_hash=coalesce(p_hash,webhook_hash),webhook_secret_cipher=p_cipher,webhook_state=p_state WHERE organization_id=p_org AND mode='live';END $$;

CREATE OR REPLACE FUNCTION platform.channel_credentials(p_id uuid, p_proof bytea)
 RETURNS jsonb
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'platform', 'pg_temp'
AS $$
 SELECT jsonb_build_object('id',id,'organization_id',organization_id,'app_id',app_id,'business_id',business_id,'phone_id',phone_id,'graph_version',graph_version,'window_seconds',window_seconds,'cipher',encode(secret_cipher,'hex')) FROM platform.channel_integrations i WHERE i.channel='whatsapp' AND i.id=p_id AND i.active AND i.worker_hash=sha256(p_proof) AND platform.channel_admitted(i.id) $$;

CREATE OR REPLACE FUNCTION platform.channel_ingress(p_id uuid,p_proof bytea,p_events jsonb) RETURNS integer LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE i platform.channel_integrations; ev jsonb; k text; n integer=0; BEGIN
 SELECT * INTO i FROM platform.channel_integrations WHERE id=p_id AND active AND worker_hash=sha256(p_proof) FOR UPDATE;
 IF i.id IS NULL OR NOT platform.channel_admitted(i.id) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 IF jsonb_typeof(p_events) IS DISTINCT FROM 'array' OR jsonb_array_length(p_events)>100 OR octet_length(p_events::text)>131072 THEN RAISE EXCEPTION 'invalid events' USING ERRCODE='23514';END IF;
 IF (SELECT count(*) FROM platform.channel_inbox WHERE integration_id=p_id AND created_at>now()-interval '1 minute')>=120 THEN RAISE EXCEPTION 'rate limited' USING ERRCODE='54000';END IF;
 FOR ev IN SELECT value FROM jsonb_array_elements(p_events) LOOP
 IF ev->>'organization_id' IS DISTINCT FROM i.organization_id::text OR ev->>'integration_id' IS DISTINCT FROM i.id::text OR ev->>'channel_type' IS DISTINCT FROM i.channel OR coalesce(ev->>'external_user_id','') !~ '^[0-9]{1,20}$' OR (ev->>'conversation_id' IS NOT NULL AND ev->>'conversation_id'<>'') OR ev->>'direction' IS DISTINCT FROM 'inbound' OR length(coalesce(ev->>'external_message_id','')) NOT BETWEEN 1 AND 256 OR (i.channel='instagram' AND (coalesce(ev->>'message_type','') NOT IN ('text','unsupported_media') OR ev->>'provider_timestamp' IS NULL OR (ev->>'provider_timestamp')::timestamptz NOT BETWEEN clock_timestamp()-interval '24 hours' AND clock_timestamp()+interval '5 minutes')) THEN RAISE EXCEPTION 'invalid event' USING ERRCODE='23514';END IF;
 k=CASE WHEN ev->>'message_type'='system_event' THEN 'status:'||(ev->>'external_message_id')||':'||(ev->>'delivery_status') ELSE 'message:'||(ev->>'external_message_id') END;
 INSERT INTO platform.channel_inbox(id,organization_id,integration_id,external_id,external_user_id,payload,channel,external_account_id) VALUES((ev->>'correlation_id')::uuid,i.organization_id,i.id,k,ev->>'external_user_id',ev,i.channel,i.phone_id) ON CONFLICT(integration_id,external_id) DO NOTHING;
 IF FOUND THEN n=n+1;END IF; END LOOP;RETURN n;END $$;

CREATE OR REPLACE FUNCTION platform.channel_scope(p_org uuid,p_conv uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.channel_inbox q JOIN platform.channel_integrations i ON i.id=q.integration_id JOIN platform.organizations o ON o.id=q.organization_id WHERE q.capability::text=current_setting('app.channel_cap',true) AND q.status='processing' AND q.lease_until>clock_timestamp() AND q.organization_id=p_org AND p_org::text=current_setting('app.organization_id',true) AND i.active AND platform.channel_admitted(i.id) AND i.channel=coalesce(nullif(current_setting('app.channel_type',true),''),'whatsapp') AND (i.channel<>'instagram' OR EXISTS(SELECT 1 FROM platform.instagram_connections ic WHERE ic.integration_id=i.id AND ic.organization_id=i.organization_id AND ic.revoked_at IS NULL AND ic.webhook_subscribed AND ic.token_expires_at>clock_timestamp() AND ic.permissions @> ARRAY['instagram_business_basic','instagram_business_manage_messages'])) AND EXISTS(SELECT 1 FROM platform.conversations c WHERE c.id=q.conversation_id AND c.organization_id=q.organization_id AND c.channel=i.channel) AND (p_conv IS NULL OR p_conv=q.conversation_id)) $$;

CREATE OR REPLACE FUNCTION platform.channel_claim(p_proof bytea,p_cap uuid,p_conv uuid,p_customer uuid) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE q platform.channel_inbox;p platform.channel_principals;i platform.channel_integrations;cutoff timestamptz;BEGIN
 UPDATE platform.channel_inbox x SET status='cancelled',capability=NULL,lease_until=NULL,last_error_code='permanent' FROM platform.channel_integrations cfg JOIN platform.instagram_connections ic ON ic.integration_id=cfg.id AND ic.organization_id=cfg.organization_id WHERE x.integration_id=cfg.id AND cfg.channel='instagram' AND cfg.worker_hash=sha256(p_proof) AND x.status IN ('pending','processing') AND (ic.revoked_at IS NOT NULL OR ic.token_expires_at<=clock_timestamp() OR NOT ic.permissions @> ARRAY['instagram_business_basic','instagram_business_manage_messages']);
 UPDATE platform.channel_inbox x SET status='failed',capability=NULL WHERE status='processing' AND lease_until<now() AND attempts>=5 AND EXISTS(SELECT 1 FROM platform.channel_integrations t WHERE t.id=x.integration_id AND t.worker_hash=sha256(p_proof));
 SELECT x.* INTO q FROM platform.channel_inbox x JOIN platform.channel_integrations cfg ON cfg.id=x.integration_id WHERE cfg.active AND platform.channel_admitted(cfg.id) AND (cfg.channel<>'instagram' OR EXISTS(SELECT 1 FROM platform.instagram_connections ic WHERE ic.integration_id=cfg.id AND ic.organization_id=cfg.organization_id AND ic.revoked_at IS NULL AND ic.webhook_subscribed AND ic.token_expires_at>clock_timestamp() AND ic.permissions @> ARRAY['instagram_business_basic','instagram_business_manage_messages'])) AND cfg.worker_hash=sha256(p_proof) AND x.attempts<5 AND ((x.status='pending' AND x.available_at<=now()) OR (x.status='processing' AND x.lease_until<now())) AND NOT EXISTS(SELECT 1 FROM platform.channel_inbox older WHERE older.integration_id=x.integration_id AND older.external_user_id=x.external_user_id AND older.status IN ('pending','processing') AND (older.created_at,older.id)<(x.created_at,x.id)) ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 SELECT * INTO i FROM platform.channel_integrations WHERE id=q.integration_id;
 IF q.channel IS DISTINCT FROM i.channel OR q.external_account_id IS DISTINCT FROM i.phone_id THEN RAISE EXCEPTION 'job binding mismatch' USING ERRCODE='23514';END IF;
 IF q.payload->>'message_type'='system_event' THEN
 UPDATE platform.channel_outbox SET status=CASE WHEN status='read' THEN 'read' WHEN status='delivered' AND q.payload->>'delivery_status' IN ('sent','failed') THEN 'delivered' ELSE q.payload->>'delivery_status' END,version=version+1 WHERE integration_id=q.integration_id AND external_user_id=q.external_user_id AND provider_id=q.payload->>'external_message_id' AND status IN ('sent','delivered','read','delivery_unknown');
 UPDATE platform.channel_inbox SET status='done' WHERE id=q.id;RETURN jsonb_build_object('system',true);END IF;
 SELECT * INTO p FROM platform.channel_principals WHERE integration_id=q.integration_id AND external_user_id=q.external_user_id;
 cutoff=least((q.payload->>'provider_timestamp')::timestamptz,q.created_at)+make_interval(secs=>i.window_seconds);
 IF p.id IS NULL THEN
 INSERT INTO platform.conversations(id,organization_id,customer_id,created_by,channel,is_test,expires_at) VALUES(p_conv,q.organization_id,p_customer,NULL,i.channel,i.mode='mock',now()+make_interval(days=>i.retention_days));
 INSERT INTO platform.channel_principals(id,organization_id,integration_id,channel,external_user_id,conversation_id,window_until) VALUES(p_customer,q.organization_id,q.integration_id,i.channel,q.external_user_id,p_conv,cutoff) RETURNING * INTO p;
 ELSE UPDATE platform.channel_principals SET window_until=greatest(window_until,cutoff) WHERE id=p.id;END IF;
 UPDATE platform.channel_inbox SET status='processing',attempts=attempts+1,capability=p_cap,lease_until=now()+interval '30 seconds',conversation_id=p.conversation_id WHERE id=q.id;
 RETURN q.payload||jsonb_build_object('organization_id',q.organization_id,'integration_id',q.integration_id,'channel_type',i.channel,'external_user_id',q.external_user_id,'external_chat_id',q.external_user_id,'direction','inbound','correlation_id',q.id,'conversation_id',p.conversation_id,'capability',p_cap);END $$;

CREATE OR REPLACE FUNCTION platform.channel_claim_send(p_proof bytea, p_cap uuid)
 RETURNS jsonb
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'platform', 'pg_temp'
AS $$
 DECLARE q platform.channel_outbox; BEGIN
 UPDATE platform.channel_outbox x SET status='delivery_unknown',capability=NULL,version=version+1 WHERE status='sending' AND lease_until<now() AND EXISTS(SELECT 1 FROM platform.channel_integrations i WHERE i.channel='whatsapp' AND i.id=x.integration_id AND i.worker_hash=sha256(p_proof));
 UPDATE platform.channel_outbox x SET status='needs_approved_template',version=version+1 WHERE status='pending' AND EXISTS(SELECT 1 FROM platform.channel_principals p JOIN platform.channel_integrations i ON i.channel='whatsapp' AND i.id=p.integration_id WHERE p.conversation_id=x.conversation_id AND p.window_until<=now() AND NOT (x.payload ? 'template_id') AND i.worker_hash=sha256(p_proof));
 SELECT x.* INTO q FROM platform.channel_outbox x JOIN platform.channel_integrations i ON i.channel='whatsapp' AND i.id=x.integration_id JOIN platform.channel_principals p ON p.integration_id=x.integration_id AND p.conversation_id=x.conversation_id JOIN platform.conversations c ON c.id=x.conversation_id WHERE i.active AND i.sending_enabled AND platform.channel_admitted(i.id) AND i.worker_hash=sha256(p_proof) AND (p.window_until>now() OR x.payload ? 'template_id') AND c.status='open' AND c.expires_at>now() AND (x.role='staff' OR c.control_mode='agent') AND x.status='pending' AND x.attempts<5 AND x.available_at<=now() AND NOT EXISTS(SELECT 1 FROM platform.channel_outbox older WHERE older.integration_id=x.integration_id AND older.external_user_id=x.external_user_id AND older.status IN ('pending','sending','delivery_unknown') AND (older.created_at,older.id)<(x.created_at,x.id)) ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 UPDATE platform.channel_outbox SET status='sending',attempts=attempts+1,capability=p_cap,lease_until=now()+interval '15 seconds',version=version+1 WHERE id=q.id;
 RETURN jsonb_build_object('id',q.id,'organization_id',q.organization_id,'integration_id',q.integration_id,'conversation_id',q.conversation_id,'external_user_id',q.external_user_id,'text',q.payload->>'text','actions',q.payload->'actions','attempts',q.attempts+1,'template_id',q.payload->>'template_id','parameters',q.payload->'parameters');END $$;

CREATE OR REPLACE FUNCTION platform.channel_admit_send(p_cap uuid)
 RETURNS boolean
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'platform', 'pg_temp'
AS $$
 SELECT EXISTS(
  SELECT 1 FROM platform.channel_outbox x
  JOIN platform.channel_integrations i ON (i.organization_id,i.id)=(x.organization_id,x.integration_id)
  JOIN platform.channel_principals p ON (p.organization_id,p.integration_id,p.external_user_id,p.conversation_id)=
    (x.organization_id,x.integration_id,x.external_user_id,x.conversation_id)
  JOIN platform.conversations c ON (c.organization_id,c.id)=(x.organization_id,x.conversation_id)
  WHERE x.capability=p_cap AND x.status='sending' AND x.lease_until>now()+interval '6 seconds'
   AND i.active AND i.sending_enabled AND platform.channel_admitted(i.id)
   AND (p.window_until>now() OR (i.channel='whatsapp' AND x.payload ? 'template_id'))
   AND c.status='open' AND c.expires_at>now()
   AND (x.role='staff' OR (c.control_mode='agent' AND platform.agent_billing_allowed(x.organization_id,'customer',NULL,clock_timestamp())))
 )
$$;

CREATE OR REPLACE FUNCTION platform.wa_provenance_valid(p_kind text,p_id uuid,p_synthetic boolean) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.wa_provider_records r WHERE (CASE WHEN p_kind='pricing' THEN r.pricing_id ELSE r.template_id END)=p_id AND r.approval_status='VERIFIED' AND r.revoked_at IS NULL AND r.verified_at<=clock_timestamp() AND r.expires_at>clock_timestamp()+interval '6 seconds' AND r.integrity_digest=platform.wa_resource_digest(p_kind,p_id) AND ((p_synthetic AND r.source_type='SYNTHETIC_TEST' AND r.verification_method='OFFLINE_DIGEST')
 OR (NOT p_synthetic AND r.source_type='VERIFIED_OPERATOR' AND r.verification_method='OPERATOR_REVIEW'
 AND platform.channel_admitted(r.integration_id)))) $$;

UPDATE platform.service_metadata SET version=55 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.wa_live_approval) OR EXISTS(SELECT 1 FROM platform.channel_integrations WHERE mode='live')
 OR EXISTS(SELECT 1 FROM platform.conversations WHERE channel='whatsapp' AND NOT is_test)
 OR EXISTS(SELECT 1 FROM platform.telegram_integrations i JOIN platform.organizations o ON o.id=i.organization_id WHERE NOT o.is_test)
 THEN RAISE EXCEPTION 'retain commercial channel evidence'; END IF;
END $$;
CREATE OR REPLACE FUNCTION platform.telegram_connect(p_id uuid,p_org uuid,p_bot bigint,p_name text,p_username text,p_cipher bytea,p_hash bytea,p_worker_hash bytea,p_mode text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ BEGIN
 IF p_mode NOT IN ('mock','live') THEN RAISE EXCEPTION 'invalid integration mode';END IF;
 IF NOT (p_org::text=current_setting('app.organization_id',true) AND platform.has_membership(p_org,true) AND platform.is_test_org(p_org)) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended('telegram-config:'||p_org::text,0));
 IF EXISTS(SELECT 1 FROM platform.telegram_integrations WHERE organization_id=p_org AND bot_id<>p_bot) THEN RAISE EXCEPTION 'bot replacement' USING ERRCODE='23505';END IF;
 INSERT INTO platform.telegram_integrations(id,organization_id,bot_id,name,username,token_cipher,webhook_hash,worker_hash,mode,webhook_state) VALUES(p_id,p_org,p_bot,p_name,p_username,p_cipher,p_hash,p_worker_hash,p_mode,CASE WHEN p_mode='mock' THEN 'synthetic_only' ELSE 'not_set' END) ON CONFLICT(organization_id) DO UPDATE SET active=true,mode=excluded.mode,webhook_state=excluded.webhook_state,last_error=NULL,worker_hash=excluded.worker_hash,token_cipher=excluded.token_cipher,webhook_hash=excluded.webhook_hash,updated_at=now();END $$;

CREATE OR REPLACE FUNCTION platform.telegram_save_webhook(p_org uuid,p_hash bytea,p_cipher bytea,p_state text) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT platform.has_membership(p_org,true) OR NOT platform.is_test_org(p_org) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 IF p_state NOT IN ('configured','disabled') THEN RAISE EXCEPTION 'invalid webhook state';END IF;
 UPDATE platform.telegram_integrations SET webhook_hash=coalesce(p_hash,webhook_hash),webhook_secret_cipher=p_cipher,webhook_state=p_state WHERE organization_id=p_org AND mode='live';END $$;

CREATE OR REPLACE FUNCTION platform.channel_credentials(p_id uuid, p_proof bytea)
 RETURNS jsonb
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'platform', 'pg_temp'
AS $$
 SELECT jsonb_build_object('id',id,'organization_id',organization_id,'app_id',app_id,'business_id',business_id,'phone_id',phone_id,'graph_version',graph_version,'window_seconds',window_seconds,'cipher',encode(secret_cipher,'hex')) FROM platform.channel_integrations i WHERE i.channel='whatsapp' AND i.id=p_id AND i.active AND i.worker_hash=sha256(p_proof) AND EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=i.organization_id AND o.is_test) $$;

CREATE OR REPLACE FUNCTION platform.channel_ingress(p_id uuid,p_proof bytea,p_events jsonb) RETURNS integer LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE i platform.channel_integrations; ev jsonb; k text; n integer=0; BEGIN
 SELECT * INTO i FROM platform.channel_integrations WHERE id=p_id AND active AND worker_hash=sha256(p_proof) FOR UPDATE;
 IF i.id IS NULL OR NOT EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=i.organization_id AND o.is_test) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 IF jsonb_typeof(p_events) IS DISTINCT FROM 'array' OR jsonb_array_length(p_events)>100 OR octet_length(p_events::text)>131072 THEN RAISE EXCEPTION 'invalid events' USING ERRCODE='23514';END IF;
 IF (SELECT count(*) FROM platform.channel_inbox WHERE integration_id=p_id AND created_at>now()-interval '1 minute')>=120 THEN RAISE EXCEPTION 'rate limited' USING ERRCODE='54000';END IF;
 FOR ev IN SELECT value FROM jsonb_array_elements(p_events) LOOP
 IF ev->>'organization_id' IS DISTINCT FROM i.organization_id::text OR ev->>'integration_id' IS DISTINCT FROM i.id::text OR ev->>'channel_type' IS DISTINCT FROM i.channel OR coalesce(ev->>'external_user_id','') !~ '^[0-9]{1,20}$' OR (ev->>'conversation_id' IS NOT NULL AND ev->>'conversation_id'<>'') OR ev->>'direction' IS DISTINCT FROM 'inbound' OR length(coalesce(ev->>'external_message_id','')) NOT BETWEEN 1 AND 256 OR (i.channel='instagram' AND (coalesce(ev->>'message_type','') NOT IN ('text','unsupported_media') OR ev->>'provider_timestamp' IS NULL OR (ev->>'provider_timestamp')::timestamptz NOT BETWEEN clock_timestamp()-interval '24 hours' AND clock_timestamp()+interval '5 minutes')) THEN RAISE EXCEPTION 'invalid event' USING ERRCODE='23514';END IF;
 k=CASE WHEN ev->>'message_type'='system_event' THEN 'status:'||(ev->>'external_message_id')||':'||(ev->>'delivery_status') ELSE 'message:'||(ev->>'external_message_id') END;
 INSERT INTO platform.channel_inbox(id,organization_id,integration_id,external_id,external_user_id,payload,channel,external_account_id) VALUES((ev->>'correlation_id')::uuid,i.organization_id,i.id,k,ev->>'external_user_id',ev,i.channel,i.phone_id) ON CONFLICT(integration_id,external_id) DO NOTHING;
 IF FOUND THEN n=n+1;END IF; END LOOP;RETURN n;END $$;

CREATE OR REPLACE FUNCTION platform.channel_scope(p_org uuid,p_conv uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.channel_inbox q JOIN platform.channel_integrations i ON i.id=q.integration_id JOIN platform.organizations o ON o.id=q.organization_id WHERE q.capability::text=current_setting('app.channel_cap',true) AND q.status='processing' AND q.lease_until>clock_timestamp() AND q.organization_id=p_org AND p_org::text=current_setting('app.organization_id',true) AND i.active AND o.is_test AND i.channel=coalesce(nullif(current_setting('app.channel_type',true),''),'whatsapp') AND (i.channel<>'instagram' OR EXISTS(SELECT 1 FROM platform.instagram_connections ic WHERE ic.integration_id=i.id AND ic.organization_id=i.organization_id AND ic.revoked_at IS NULL AND ic.webhook_subscribed AND ic.token_expires_at>clock_timestamp() AND ic.permissions @> ARRAY['instagram_business_basic','instagram_business_manage_messages'])) AND EXISTS(SELECT 1 FROM platform.conversations c WHERE c.id=q.conversation_id AND c.organization_id=q.organization_id AND c.channel=i.channel) AND (p_conv IS NULL OR p_conv=q.conversation_id)) $$;

CREATE OR REPLACE FUNCTION platform.channel_claim_send(p_proof bytea, p_cap uuid)
 RETURNS jsonb
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'platform', 'pg_temp'
AS $$
 DECLARE q platform.channel_outbox; BEGIN
 UPDATE platform.channel_outbox x SET status='delivery_unknown',capability=NULL,version=version+1 WHERE status='sending' AND lease_until<now() AND EXISTS(SELECT 1 FROM platform.channel_integrations i WHERE i.channel='whatsapp' AND i.id=x.integration_id AND i.worker_hash=sha256(p_proof));
 UPDATE platform.channel_outbox x SET status='needs_approved_template',version=version+1 WHERE status='pending' AND EXISTS(SELECT 1 FROM platform.channel_principals p JOIN platform.channel_integrations i ON i.channel='whatsapp' AND i.id=p.integration_id WHERE p.conversation_id=x.conversation_id AND p.window_until<=now() AND NOT (x.payload ? 'template_id') AND i.worker_hash=sha256(p_proof));
 SELECT x.* INTO q FROM platform.channel_outbox x JOIN platform.channel_integrations i ON i.channel='whatsapp' AND i.id=x.integration_id JOIN platform.channel_principals p ON p.integration_id=x.integration_id AND p.conversation_id=x.conversation_id JOIN platform.conversations c ON c.id=x.conversation_id WHERE i.active AND i.sending_enabled AND i.mode='mock' AND i.worker_hash=sha256(p_proof) AND (p.window_until>now() OR x.payload ? 'template_id') AND c.status='open' AND c.expires_at>now() AND (x.role='staff' OR c.control_mode='agent') AND x.status='pending' AND x.attempts<5 AND x.available_at<=now() AND NOT EXISTS(SELECT 1 FROM platform.channel_outbox older WHERE older.integration_id=x.integration_id AND older.external_user_id=x.external_user_id AND older.status IN ('pending','sending','delivery_unknown') AND (older.created_at,older.id)<(x.created_at,x.id)) ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 UPDATE platform.channel_outbox SET status='sending',attempts=attempts+1,capability=p_cap,lease_until=now()+interval '15 seconds',version=version+1 WHERE id=q.id;
 RETURN jsonb_build_object('id',q.id,'organization_id',q.organization_id,'integration_id',q.integration_id,'conversation_id',q.conversation_id,'external_user_id',q.external_user_id,'text',q.payload->>'text','actions',q.payload->'actions','attempts',q.attempts+1,'template_id',q.payload->>'template_id','parameters',q.payload->'parameters');END $$;

CREATE OR REPLACE FUNCTION platform.channel_admit_send(p_cap uuid)
 RETURNS boolean
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'platform', 'pg_temp'
AS $$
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

CREATE OR REPLACE FUNCTION platform.wa_provenance_valid(p_kind text,p_id uuid,p_synthetic boolean) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.wa_provider_records r WHERE (CASE WHEN p_kind='pricing' THEN r.pricing_id ELSE r.template_id END)=p_id AND r.approval_status='VERIFIED' AND r.revoked_at IS NULL AND r.verified_at<=clock_timestamp() AND r.expires_at>clock_timestamp()+interval '6 seconds' AND r.integrity_digest=platform.wa_resource_digest(p_kind,p_id) AND p_synthetic AND r.source_type='SYNTHETIC_TEST' AND r.verification_method='OFFLINE_DIGEST') $$;
DROP FUNCTION platform.wa_budget_admitted(bytea,uuid,bigint,bigint);
DROP FUNCTION platform.wa_connect_live(uuid,uuid,text,text,text,text,bytea,bytea,integer,integer);
CREATE OR REPLACE FUNCTION platform.channel_claim(p_proof bytea,p_cap uuid,p_conv uuid,p_customer uuid) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE q platform.channel_inbox;p platform.channel_principals;i platform.channel_integrations;cutoff timestamptz;BEGIN
 UPDATE platform.channel_inbox x SET status='cancelled',capability=NULL,lease_until=NULL,last_error_code='permanent' FROM platform.channel_integrations cfg JOIN platform.instagram_connections ic ON ic.integration_id=cfg.id AND ic.organization_id=cfg.organization_id WHERE x.integration_id=cfg.id AND cfg.channel='instagram' AND cfg.worker_hash=sha256(p_proof) AND x.status IN ('pending','processing') AND (ic.revoked_at IS NOT NULL OR ic.token_expires_at<=clock_timestamp() OR NOT ic.permissions @> ARRAY['instagram_business_basic','instagram_business_manage_messages']);
 UPDATE platform.channel_inbox x SET status='failed',capability=NULL WHERE status='processing' AND lease_until<now() AND attempts>=5 AND EXISTS(SELECT 1 FROM platform.channel_integrations t WHERE t.id=x.integration_id AND t.worker_hash=sha256(p_proof));
 SELECT x.* INTO q FROM platform.channel_inbox x JOIN platform.channel_integrations cfg ON cfg.id=x.integration_id WHERE cfg.active AND (cfg.channel<>'instagram' OR EXISTS(SELECT 1 FROM platform.instagram_connections ic WHERE ic.integration_id=cfg.id AND ic.organization_id=cfg.organization_id AND ic.revoked_at IS NULL AND ic.webhook_subscribed AND ic.token_expires_at>clock_timestamp() AND ic.permissions @> ARRAY['instagram_business_basic','instagram_business_manage_messages'])) AND cfg.worker_hash=sha256(p_proof) AND x.attempts<5 AND ((x.status='pending' AND x.available_at<=now()) OR (x.status='processing' AND x.lease_until<now())) AND NOT EXISTS(SELECT 1 FROM platform.channel_inbox older WHERE older.integration_id=x.integration_id AND older.external_user_id=x.external_user_id AND older.status IN ('pending','processing') AND (older.created_at,older.id)<(x.created_at,x.id)) ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 SELECT * INTO i FROM platform.channel_integrations WHERE id=q.integration_id;
 IF q.channel IS DISTINCT FROM i.channel OR q.external_account_id IS DISTINCT FROM i.phone_id THEN RAISE EXCEPTION 'job binding mismatch' USING ERRCODE='23514';END IF;
 IF q.payload->>'message_type'='system_event' THEN
 UPDATE platform.channel_outbox SET status=CASE WHEN status='read' THEN 'read' WHEN status='delivered' AND q.payload->>'delivery_status' IN ('sent','failed') THEN 'delivered' ELSE q.payload->>'delivery_status' END,version=version+1 WHERE integration_id=q.integration_id AND external_user_id=q.external_user_id AND provider_id=q.payload->>'external_message_id' AND status IN ('sent','delivered','read','delivery_unknown');
 UPDATE platform.channel_inbox SET status='done' WHERE id=q.id;RETURN jsonb_build_object('system',true);END IF;
 SELECT * INTO p FROM platform.channel_principals WHERE integration_id=q.integration_id AND external_user_id=q.external_user_id;
 cutoff=least((q.payload->>'provider_timestamp')::timestamptz,q.created_at)+make_interval(secs=>i.window_seconds);
 IF p.id IS NULL THEN
 INSERT INTO platform.conversations(id,organization_id,customer_id,created_by,channel,expires_at) VALUES(p_conv,q.organization_id,p_customer,NULL,i.channel,now()+make_interval(days=>i.retention_days));
 INSERT INTO platform.channel_principals(id,organization_id,integration_id,channel,external_user_id,conversation_id,window_until) VALUES(p_customer,q.organization_id,q.integration_id,i.channel,q.external_user_id,p_conv,cutoff) RETURNING * INTO p;
 ELSE UPDATE platform.channel_principals SET window_until=greatest(window_until,cutoff) WHERE id=p.id;END IF;
 UPDATE platform.channel_inbox SET status='processing',attempts=attempts+1,capability=p_cap,lease_until=now()+interval '30 seconds',conversation_id=p.conversation_id WHERE id=q.id;
 RETURN q.payload||jsonb_build_object('organization_id',q.organization_id,'integration_id',q.integration_id,'channel_type',i.channel,'external_user_id',q.external_user_id,'external_chat_id',q.external_user_id,'direction','inbound','correlation_id',q.id,'conversation_id',p.conversation_id,'capability',p_cap);END $$;
DROP FUNCTION platform.channel_admitted(uuid);
DROP FUNCTION platform.wa_account_approved(uuid,text,text,text,text);
DROP TABLE platform.wa_live_approval;
ALTER TABLE platform.channel_integrations DROP CONSTRAINT channel_integrations_mode_check;
ALTER TABLE platform.channel_integrations ADD CONSTRAINT channel_integrations_mode_check CHECK(mode='mock');
ALTER TABLE platform.conversations DROP CONSTRAINT conversations_is_test_check;
ALTER TABLE platform.conversations ADD CONSTRAINT conversations_is_test_check CHECK(is_test OR (channel='telegram' AND created_by IS NULL));
UPDATE platform.service_metadata SET version=54 WHERE singleton;
-- +goose StatementEnd
