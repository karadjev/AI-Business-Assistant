-- +goose Up
-- +goose StatementBegin
-- One operator-managed Telegram pilot. No application write access.
CREATE TABLE platform.customer_pilot_admission (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 organization_id uuid NOT NULL REFERENCES platform.organizations(id),
 agent_id text NOT NULL CHECK (agent_id='customer'),
 channel text NOT NULL CHECK (channel='telegram'),
 enabled boolean NOT NULL DEFAULT false,
 expires_at timestamptz NOT NULL CHECK (isfinite(expires_at))
);
ALTER TABLE platform.customer_pilot_admission ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.customer_pilot_admission FORCE ROW LEVEL SECURITY;
CREATE POLICY migration_owner ON platform.customer_pilot_admission TO aba_migrator USING (true) WITH CHECK (true);

CREATE FUNCTION platform.customer_pilot_active(p_org uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(
  SELECT 1 FROM platform.customer_pilot_admission p
  JOIN platform.organizations o ON o.id=p.organization_id
  JOIN platform.commercial_subscriptions s ON s.organization_id=o.id
  WHERE p.organization_id=p_org AND p.enabled AND p.expires_at>statement_timestamp()
   AND NOT o.is_test AND o.business_model IN ('trade','hybrid') AND s.agent_billing AND s.status='active'
   AND EXISTS(SELECT 1 FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i
    ON (i.organization_id,i.id)=(l.organization_id,l.invoice_id)
    WHERE i.organization_id=p_org AND (l.agent_id='customer' OR l.product_code='FULL_BUSINESS')
     AND i.captured_at IS NOT NULL AND i.refunded<i.amount
     AND l.starts_at<=statement_timestamp() AND l.ends_at>statement_timestamp())
   AND EXISTS(SELECT 1 FROM platform.knowledge_entries k WHERE k.organization_id=p_org AND k.status='approved')
 )
$$;
REVOKE ALL ON FUNCTION platform.customer_pilot_active(uuid) FROM PUBLIC;

-- Keep the synthetic channel capability and its order permissions unchanged.
CREATE FUNCTION platform.pilot_telegram_scope(p_org uuid,p_conv uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT p_org::text IS NOT DISTINCT FROM current_setting('app.organization_id',true)
  AND platform.customer_pilot_active(p_org) AND EXISTS(
   SELECT 1 FROM platform.telegram_inbox q JOIN platform.telegram_integrations i
    ON (i.organization_id,i.id)=(q.organization_id,q.integration_id)
   JOIN platform.conversations c ON (c.organization_id,c.id)=(q.organization_id,q.conversation_id)
   WHERE q.organization_id=p_org AND q.capability::text=current_setting('app.telegram_cap',true)
    AND q.status='processing' AND q.lease_until>clock_timestamp() AND i.active AND i.mode='live' AND i.webhook_state='configured'
    AND c.channel='telegram' AND NOT c.is_test
    AND (p_conv IS NULL OR c.id=p_conv)
  )
$$;
REVOKE ALL ON FUNCTION platform.pilot_telegram_scope(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.pilot_telegram_scope(uuid,uuid) TO aba_app;

-- Staff can read and take over existing pilot conversations, even after
-- withdrawal, without granting access to the rest of the organization.
CREATE FUNCTION platform.pilot_telegram_staff(p_org uuid,p_conv uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT p_org::text IS NOT DISTINCT FROM current_setting('app.organization_id',true)
  AND platform.can_operate_orders(p_org) AND EXISTS(
   SELECT 1 FROM platform.conversations c WHERE (c.organization_id,c.id)=(p_org,p_conv)
    AND c.channel='telegram' AND NOT c.is_test
  )
$$;
REVOKE ALL ON FUNCTION platform.pilot_telegram_staff(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.pilot_telegram_staff(uuid,uuid) TO aba_app;

ALTER TABLE platform.conversations DROP CONSTRAINT conversations_is_test_check;
ALTER TABLE platform.conversations ADD CONSTRAINT conversations_is_test_check CHECK(is_test OR (channel='telegram' AND created_by IS NULL));

CREATE POLICY pilot_read ON platform.conversations FOR SELECT TO aba_app
 USING (platform.pilot_telegram_scope(organization_id,id) OR platform.pilot_telegram_staff(organization_id,id));
-- Updating identity would invalidate the capability and is never needed.
CREATE FUNCTION platform.pilot_conversation_identity() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF NOT OLD.is_test AND
  (NEW.organization_id,NEW.id,NEW.customer_id,NEW.channel,NEW.is_test,NEW.created_by)
  IS DISTINCT FROM
  (OLD.organization_id,OLD.id,OLD.customer_id,OLD.channel,OLD.is_test,OLD.created_by) THEN
  RAISE EXCEPTION 'pilot conversation identity is immutable' USING ERRCODE='42501';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER pilot_conversation_identity BEFORE UPDATE ON platform.conversations
 FOR EACH ROW EXECUTE FUNCTION platform.pilot_conversation_identity();
CREATE POLICY pilot_update ON platform.conversations FOR UPDATE TO aba_app
 USING (platform.pilot_telegram_scope(organization_id,id) OR platform.pilot_telegram_staff(organization_id,id))
 WITH CHECK (NOT is_test AND channel='telegram' AND created_by IS NULL AND
  (platform.pilot_telegram_scope(organization_id,id) OR (control_mode='human' AND platform.pilot_telegram_staff(organization_id,id))));
CREATE POLICY pilot_read ON platform.messages FOR SELECT TO aba_app
 USING (platform.pilot_telegram_scope(organization_id,conversation_id) OR platform.pilot_telegram_staff(organization_id,conversation_id));
CREATE POLICY pilot_insert ON platform.messages FOR INSERT TO aba_app
 WITH CHECK ((actor_id IS NULL AND role IN ('customer','assistant','system') AND platform.pilot_telegram_scope(organization_id,conversation_id))
  OR (role='staff' AND actor_id=platform.current_user_id() AND platform.pilot_telegram_staff(organization_id,conversation_id)));
CREATE POLICY pilot_read ON platform.conversation_events FOR SELECT TO aba_app
 USING (platform.pilot_telegram_scope(organization_id,conversation_id) OR platform.pilot_telegram_staff(organization_id,conversation_id));
CREATE POLICY pilot_insert ON platform.conversation_events FOR INSERT TO aba_app
 WITH CHECK ((actor_id IS NULL AND platform.pilot_telegram_scope(organization_id,conversation_id))
 OR (actor_id=platform.current_user_id() AND kind='handoff' AND platform.pilot_telegram_staff(organization_id,conversation_id)));
CREATE POLICY pilot_read ON platform.ai_settings FOR SELECT TO aba_app USING (platform.pilot_telegram_scope(organization_id,NULL));
CREATE POLICY pilot_read ON platform.ai_usage FOR SELECT TO aba_app USING (platform.pilot_telegram_scope(organization_id,NULL));
CREATE POLICY pilot_insert ON platform.ai_usage FOR INSERT TO aba_app WITH CHECK (platform.pilot_telegram_scope(organization_id,NULL));
CREATE POLICY pilot_update ON platform.ai_usage FOR UPDATE TO aba_app USING (platform.pilot_telegram_scope(organization_id,NULL)) WITH CHECK (platform.pilot_telegram_scope(organization_id,NULL));
CREATE POLICY pilot_read ON platform.agent_metrics FOR SELECT TO aba_app USING (platform.pilot_telegram_scope(organization_id,NULL));
CREATE POLICY pilot_insert ON platform.agent_metrics FOR INSERT TO aba_app WITH CHECK (platform.pilot_telegram_scope(organization_id,NULL));
CREATE POLICY pilot_update ON platform.agent_metrics FOR UPDATE TO aba_app USING (platform.pilot_telegram_scope(organization_id,NULL)) WITH CHECK (platform.pilot_telegram_scope(organization_id,NULL));

CREATE OR REPLACE FUNCTION platform.telegram_webhook_hash(p_id uuid) RETURNS bytea LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ SELECT webhook_hash FROM platform.telegram_integrations i JOIN platform.organizations o ON o.id=i.organization_id WHERE i.id=p_id AND i.active AND (o.is_test OR (i.mode='live' AND i.webhook_state='configured' AND platform.customer_pilot_active(i.organization_id))) $$;

CREATE OR REPLACE FUNCTION platform.telegram_ingress(p_id uuid,p_secret bytea,p_event uuid,p_update bigint,p_user bigint,p_chat bigint,p_payload jsonb) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE org uuid; BEGIN
 SELECT i.organization_id INTO org FROM platform.telegram_integrations i JOIN platform.organizations o ON o.id=i.organization_id WHERE i.id=p_id AND i.active AND (o.is_test OR (i.mode='live' AND i.webhook_state='configured' AND platform.customer_pilot_active(i.organization_id) AND NOT (p_payload ? 'callback_query'))) AND i.webhook_hash=p_secret;
 IF org IS NULL OR p_user<=0 OR p_chat<>p_user OR p_update<0 OR octet_length(p_payload::text)>16384 THEN RAISE EXCEPTION 'invalid ingress' USING ERRCODE='42501'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_id::text,0));
 IF EXISTS(SELECT 1 FROM platform.telegram_inbox WHERE integration_id=p_id AND update_id=p_update) THEN RETURN false;END IF;
 IF (SELECT count(*) FROM platform.telegram_inbox WHERE integration_id=p_id AND created_at>now()-interval '1 minute')>=120 THEN RAISE EXCEPTION 'ingress quota' USING ERRCODE='54000';END IF;
 INSERT INTO platform.telegram_inbox(id,organization_id,integration_id,update_id,user_id,chat_id,payload) VALUES(p_event,org,p_id,p_update,p_user,p_chat,p_payload);RETURN true;END $$;

CREATE OR REPLACE FUNCTION platform.telegram_claim(p_cap uuid,p_conv uuid,p_customer uuid,p_principal uuid,p_days integer,p_worker bytea,p_allowed bigint[],p_mode text) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE q platform.telegram_inbox; conv uuid; BEGIN
 UPDATE platform.telegram_inbox expired_job SET status='failed',capability=NULL,last_error='RETRY_EXHAUSTED' WHERE status='processing' AND lease_until<now() AND attempts>=5 AND EXISTS(SELECT 1 FROM platform.telegram_integrations i WHERE i.id=expired_job.integration_id AND i.worker_hash=sha256(p_worker));
 IF p_days<1 OR p_days>30 THEN RAISE EXCEPTION 'retention' USING ERRCODE='22003'; END IF;
 SELECT x.* INTO q FROM platform.telegram_inbox x JOIN platform.telegram_integrations i ON i.id=x.integration_id
 WHERE (platform.is_test_org(i.organization_id) OR (i.mode='live' AND i.webhook_state='configured' AND platform.customer_pilot_active(i.organization_id) AND NOT (x.payload ? 'callback_query')))
 AND i.mode=p_mode AND (p_mode='mock' AND p_allowed IS NULL OR x.user_id=ANY(p_allowed)) AND i.active AND i.worker_hash=sha256(p_worker) AND x.attempts<5 AND ((x.status='pending' AND x.available_at<=now()) OR (x.status='processing' AND x.lease_until<now()))
 AND NOT EXISTS(SELECT 1 FROM platform.telegram_inbox older WHERE older.integration_id=x.integration_id AND older.chat_id=x.chat_id AND older.status IN ('pending','processing') AND (older.created_at,older.id)<(x.created_at,x.id))
 ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 SELECT conversation_id INTO conv FROM platform.telegram_principals WHERE integration_id=q.integration_id AND chat_id=q.chat_id AND user_id=q.user_id;
 IF conv IS NULL THEN
 conv=p_conv;
 INSERT INTO platform.conversations(id,organization_id,customer_id,created_by,channel,is_test,expires_at) VALUES(conv,q.organization_id,p_customer,NULL,'telegram',platform.is_test_org(q.organization_id),now()+make_interval(days=>p_days));
 INSERT INTO platform.telegram_principals(id,organization_id,integration_id,user_id,chat_id,conversation_id) VALUES(p_principal,q.organization_id,q.integration_id,q.user_id,q.chat_id,conv);
 INSERT INTO platform.conversation_events(id,organization_id,conversation_id,kind) VALUES(p_principal,q.organization_id,conv,'created');
 END IF;
 UPDATE platform.telegram_inbox SET status='processing',attempts=attempts+1,lease_until=now()+interval '30 seconds',capability=p_cap,conversation_id=conv WHERE id=q.id;
 RETURN jsonb_build_object('id',q.id,'organization_id',q.organization_id,'integration_id',q.integration_id,'conversation_id',conv,'capability',p_cap,'payload',q.payload,'chat_id',q.chat_id,'attempts',q.attempts+1);
 END $$;

CREATE OR REPLACE FUNCTION platform.telegram_claim_send(p_cap uuid,p_worker bytea,p_allowed bigint[],p_mode text) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE q platform.telegram_outbox; cipher bytea; BEGIN
 UPDATE platform.telegram_outbox expired_job SET status='uncertain',last_error='DELIVERY_UNKNOWN',capability=NULL WHERE status='sending' AND lease_until<now() AND EXISTS(SELECT 1 FROM platform.telegram_integrations i WHERE i.id=expired_job.integration_id AND i.worker_hash=sha256(p_worker));
 SELECT x.* INTO q FROM platform.telegram_outbox x JOIN platform.telegram_integrations i ON i.id=x.integration_id
 WHERE (platform.is_test_org(i.organization_id) OR
  (i.mode='live' AND i.webhook_state='configured' AND platform.customer_pilot_active(i.organization_id)))
 AND i.mode=p_mode AND (p_mode='mock' AND p_allowed IS NULL OR x.chat_id=ANY(p_allowed)) AND (p_mode='mock' OR EXISTS(SELECT 1 FROM platform.ai_settings settings WHERE settings.organization_id=x.organization_id AND settings.telegram_sending_enabled)) AND i.active AND i.worker_hash=sha256(p_worker) AND x.status='pending' AND x.available_at<=now() AND x.attempts<5
 AND NOT EXISTS(SELECT 1 FROM platform.telegram_outbox older WHERE older.integration_id=x.integration_id AND older.chat_id=x.chat_id AND older.status IN ('pending','sending','uncertain') AND (older.created_at,older.id)<(x.created_at,x.id))
 ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 SELECT token_cipher INTO cipher FROM platform.telegram_integrations WHERE id=q.integration_id;
 UPDATE platform.telegram_outbox SET status='sending',attempts=attempts+1,lease_until=now()+interval '15 seconds',capability=p_cap WHERE id=q.id;
 RETURN jsonb_build_object('id',q.id,'attempts',q.attempts+1,'organization_id',q.organization_id,'capability',p_cap,'chat_id',q.chat_id,'payload',q.payload,'token_cipher',encode(cipher,'hex'));
 END $$;

CREATE OR REPLACE FUNCTION platform.telegram_prepare_send(p_cap uuid,p_worker bytea,p_mode text,p_allowed bigint[]) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE integration uuid; key bigint; valid boolean; BEGIN
 SELECT i.id INTO integration FROM platform.telegram_outbox q JOIN platform.telegram_integrations i ON i.id=q.integration_id WHERE q.capability=p_cap AND q.status='sending' AND i.worker_hash=sha256(p_worker);
 IF integration IS NULL THEN RETURN NULL;END IF;
 key=hashtextextended('telegram-send:'||integration::text,0);
 PERFORM pg_advisory_lock(key);
 SELECT EXISTS(SELECT 1 FROM platform.telegram_outbox q JOIN platform.telegram_integrations i ON i.id=q.integration_id JOIN platform.conversations c ON c.organization_id=q.organization_id AND c.id=q.conversation_id LEFT JOIN platform.messages m ON m.id::text=q.message_key AND m.organization_id=q.organization_id AND m.conversation_id=q.conversation_id
 WHERE q.capability=p_cap AND q.status='sending' AND q.lease_until>clock_timestamp() AND i.active AND i.mode=p_mode AND i.worker_hash=sha256(p_worker) AND (platform.is_test_org(i.organization_id) OR (i.mode='live' AND i.webhook_state='configured' AND platform.customer_pilot_active(i.organization_id)))
 AND (p_mode='mock' AND p_allowed IS NULL OR q.chat_id=ANY(p_allowed))
 AND (p_mode='mock' OR EXISTS(SELECT 1 FROM platform.ai_settings s WHERE s.organization_id=q.organization_id AND s.telegram_sending_enabled))
 AND c.status='open' AND c.expires_at>clock_timestamp()
 AND (c.is_test OR (q.booking_order_id IS NULL AND (m.role='staff' OR (m.role='assistant' AND (m.data->>'local'='true' OR m.data->>'handoff_notice'='true' OR EXISTS(
   SELECT 1 FROM platform.knowledge_entries k
   WHERE k.organization_id=m.organization_id AND k.status='approved'
    AND m.data->>'knowledge_entry_id'=k.id::text AND m.data->>'knowledge_version'=k.version::text
    AND m.content=k.answer))))))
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

CREATE OR REPLACE FUNCTION platform.communication_context(p_org uuid,p_conv uuid,p_key text)
RETURNS TABLE(model text, industry text, entry_id uuid, entry_version bigint, answer text, category text, auto_enabled boolean, review_enabled boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT o.business_model,o.industry_profile,k.id,k.version,k.answer,k.category,coalesce(a.auto_enabled,true),o.inbox_review_enabled
 FROM platform.organizations o JOIN platform.conversations c ON c.organization_id=o.id AND c.id=p_conv
 LEFT JOIN platform.knowledge_entries k ON k.organization_id=o.id AND k.question_key=p_key AND k.status='approved'
 LEFT JOIN platform.ai_settings a ON a.organization_id=o.id
 WHERE o.id=p_org AND c.status='open' AND c.expires_at>now() AND ((o.is_test AND (
  (p_org::text=current_setting('app.organization_id',true) AND platform.can_operate_orders(p_org))
  OR platform.telegram_scope(p_org,p_conv) OR platform.channel_scope(p_org,p_conv)))
 OR (c.channel='telegram' AND platform.pilot_telegram_scope(p_org,p_conv)))
$$;

CREATE OR REPLACE FUNCTION platform.agent_customer_reply_allowed(p_org uuid,p_conv uuid) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT (
  platform.has_membership(p_org,true) OR platform.channel_scope(p_org,p_conv) OR platform.telegram_scope(p_org,p_conv) OR platform.pilot_telegram_scope(p_org,p_conv)) THEN
  RETURN false;
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 IF EXISTS(SELECT 1 FROM platform.conversations WHERE (organization_id,id)=(p_org,p_conv) AND NOT is_test) THEN
  RETURN platform.pilot_telegram_scope(p_org,p_conv);
 END IF;
 RETURN platform.agent_billing_allowed(p_org,'customer',NULL,clock_timestamp());
END $$;

UPDATE platform.service_metadata SET version=48 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM platform.conversations WHERE NOT is_test)
    OR EXISTS(SELECT 1 FROM platform.customer_pilot_admission) THEN
  RAISE EXCEPTION 'rollback refused: preserve pilot configuration and conversation history';
 END IF;
END $$;
DROP POLICY pilot_read ON platform.agent_metrics;
DROP POLICY pilot_insert ON platform.agent_metrics;
DROP POLICY pilot_update ON platform.agent_metrics;
DROP POLICY pilot_read ON platform.ai_usage;
DROP POLICY pilot_insert ON platform.ai_usage;
DROP POLICY pilot_update ON platform.ai_usage;
DROP POLICY pilot_read ON platform.ai_settings;
DROP POLICY pilot_read ON platform.conversation_events;
DROP POLICY pilot_insert ON platform.conversation_events;
DROP POLICY pilot_read ON platform.messages;
DROP POLICY pilot_insert ON platform.messages;
DROP TRIGGER pilot_conversation_identity ON platform.conversations;
DROP FUNCTION platform.pilot_conversation_identity();
DROP POLICY pilot_read ON platform.conversations;
DROP POLICY pilot_update ON platform.conversations;

CREATE OR REPLACE FUNCTION platform.telegram_webhook_hash(p_id uuid) RETURNS bytea LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$ SELECT webhook_hash FROM platform.telegram_integrations i JOIN platform.organizations o ON o.id=i.organization_id WHERE i.id=p_id AND i.active AND o.is_test $$;

CREATE OR REPLACE FUNCTION platform.telegram_ingress(p_id uuid,p_secret bytea,p_event uuid,p_update bigint,p_user bigint,p_chat bigint,p_payload jsonb) RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE org uuid; BEGIN
 SELECT i.organization_id INTO org FROM platform.telegram_integrations i JOIN platform.organizations o ON o.id=i.organization_id WHERE i.id=p_id AND i.active AND o.is_test AND i.webhook_hash=p_secret;
 IF org IS NULL OR p_user<=0 OR p_chat<>p_user OR p_update<0 OR octet_length(p_payload::text)>16384 THEN RAISE EXCEPTION 'invalid ingress' USING ERRCODE='42501'; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_id::text,0));
 IF EXISTS(SELECT 1 FROM platform.telegram_inbox WHERE integration_id=p_id AND update_id=p_update) THEN RETURN false;END IF;
 IF (SELECT count(*) FROM platform.telegram_inbox WHERE integration_id=p_id AND created_at>now()-interval '1 minute')>=120 THEN RAISE EXCEPTION 'ingress quota' USING ERRCODE='54000';END IF;
 INSERT INTO platform.telegram_inbox(id,organization_id,integration_id,update_id,user_id,chat_id,payload) VALUES(p_event,org,p_id,p_update,p_user,p_chat,p_payload);RETURN true;END $$;

CREATE OR REPLACE FUNCTION platform.telegram_claim(p_cap uuid,p_conv uuid,p_customer uuid,p_principal uuid,p_days integer,p_worker bytea,p_allowed bigint[],p_mode text) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE q platform.telegram_inbox; conv uuid; BEGIN
 UPDATE platform.telegram_inbox expired_job SET status='failed',capability=NULL,last_error='RETRY_EXHAUSTED' WHERE status='processing' AND lease_until<now() AND attempts>=5 AND EXISTS(SELECT 1 FROM platform.telegram_integrations i WHERE i.id=expired_job.integration_id AND i.worker_hash=sha256(p_worker));
 IF p_days<1 OR p_days>30 THEN RAISE EXCEPTION 'retention' USING ERRCODE='22003'; END IF;
 SELECT x.* INTO q FROM platform.telegram_inbox x JOIN platform.telegram_integrations i ON i.id=x.integration_id
 WHERE i.mode=p_mode AND (p_mode='mock' AND p_allowed IS NULL OR x.user_id=ANY(p_allowed)) AND i.active AND i.worker_hash=sha256(p_worker) AND x.attempts<5 AND ((x.status='pending' AND x.available_at<=now()) OR (x.status='processing' AND x.lease_until<now()))
 AND NOT EXISTS(SELECT 1 FROM platform.telegram_inbox older WHERE older.integration_id=x.integration_id AND older.chat_id=x.chat_id AND older.status IN ('pending','processing') AND (older.created_at,older.id)<(x.created_at,x.id))
 ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 SELECT conversation_id INTO conv FROM platform.telegram_principals WHERE integration_id=q.integration_id AND chat_id=q.chat_id AND user_id=q.user_id;
 IF conv IS NULL THEN
 conv=p_conv;
 INSERT INTO platform.conversations(id,organization_id,customer_id,created_by,channel,expires_at) VALUES(conv,q.organization_id,p_customer,NULL,'telegram',now()+make_interval(days=>p_days));
 INSERT INTO platform.telegram_principals(id,organization_id,integration_id,user_id,chat_id,conversation_id) VALUES(p_principal,q.organization_id,q.integration_id,q.user_id,q.chat_id,conv);
 INSERT INTO platform.conversation_events(id,organization_id,conversation_id,kind) VALUES(p_principal,q.organization_id,conv,'created');
 END IF;
 UPDATE platform.telegram_inbox SET status='processing',attempts=attempts+1,lease_until=now()+interval '30 seconds',capability=p_cap,conversation_id=conv WHERE id=q.id;
 RETURN jsonb_build_object('id',q.id,'organization_id',q.organization_id,'integration_id',q.integration_id,'conversation_id',conv,'capability',p_cap,'payload',q.payload,'chat_id',q.chat_id,'attempts',q.attempts+1);
 END $$;

CREATE OR REPLACE FUNCTION platform.telegram_claim_send(p_cap uuid,p_worker bytea,p_allowed bigint[],p_mode text) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE q platform.telegram_outbox; cipher bytea; BEGIN
 UPDATE platform.telegram_outbox expired_job SET status='uncertain',last_error='DELIVERY_UNKNOWN',capability=NULL WHERE status='sending' AND lease_until<now() AND EXISTS(SELECT 1 FROM platform.telegram_integrations i WHERE i.id=expired_job.integration_id AND i.worker_hash=sha256(p_worker));
 SELECT x.* INTO q FROM platform.telegram_outbox x JOIN platform.telegram_integrations i ON i.id=x.integration_id
 WHERE i.mode=p_mode AND (p_mode='mock' AND p_allowed IS NULL OR x.chat_id=ANY(p_allowed)) AND (p_mode='mock' OR EXISTS(SELECT 1 FROM platform.ai_settings settings WHERE settings.organization_id=x.organization_id AND settings.telegram_sending_enabled)) AND i.active AND i.worker_hash=sha256(p_worker) AND x.status='pending' AND x.available_at<=now() AND x.attempts<5
 AND NOT EXISTS(SELECT 1 FROM platform.telegram_outbox older WHERE older.integration_id=x.integration_id AND older.chat_id=x.chat_id AND older.status IN ('pending','sending','uncertain') AND (older.created_at,older.id)<(x.created_at,x.id))
 ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 SELECT token_cipher INTO cipher FROM platform.telegram_integrations WHERE id=q.integration_id;
 UPDATE platform.telegram_outbox SET status='sending',attempts=attempts+1,lease_until=now()+interval '15 seconds',capability=p_cap WHERE id=q.id;
 RETURN jsonb_build_object('id',q.id,'attempts',q.attempts+1,'organization_id',q.organization_id,'capability',p_cap,'chat_id',q.chat_id,'payload',q.payload,'token_cipher',encode(cipher,'hex'));
 END $$;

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

CREATE OR REPLACE FUNCTION platform.communication_context(p_org uuid,p_conv uuid,p_key text)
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

CREATE OR REPLACE FUNCTION platform.agent_customer_reply_allowed(p_org uuid,p_conv uuid) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT (
  platform.has_membership(p_org,true) OR platform.channel_scope(p_org,p_conv) OR platform.telegram_scope(p_org,p_conv)) THEN
  RETURN false;
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended(p_org::text,8381));
 RETURN platform.agent_billing_allowed(p_org,'customer',NULL,clock_timestamp());
END $$;

DROP FUNCTION platform.pilot_telegram_staff(uuid,uuid),platform.pilot_telegram_scope(uuid,uuid),platform.customer_pilot_active(uuid);
DROP TABLE platform.customer_pilot_admission;
ALTER TABLE platform.conversations DROP CONSTRAINT conversations_is_test_check;
ALTER TABLE platform.conversations ADD CONSTRAINT conversations_is_test_check CHECK(is_test);
UPDATE platform.service_metadata SET version=47 WHERE singleton;
-- +goose StatementEnd
