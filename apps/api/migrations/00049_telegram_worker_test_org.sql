-- +goose Up
-- +goose StatementBegin
-- Workers authenticate with the integration proof, not an organization member session.
-- Preserve the separate admission rules for real customer pilots.
CREATE OR REPLACE FUNCTION platform.telegram_claim(p_cap uuid,p_conv uuid,p_customer uuid,p_principal uuid,p_days integer,p_worker bytea,p_allowed bigint[],p_mode text) RETURNS jsonb LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE q platform.telegram_inbox; conv uuid; BEGIN
 UPDATE platform.telegram_inbox expired_job SET status='failed',capability=NULL,last_error='RETRY_EXHAUSTED' WHERE status='processing' AND lease_until<now() AND attempts>=5 AND EXISTS(SELECT 1 FROM platform.telegram_integrations i WHERE i.id=expired_job.integration_id AND i.worker_hash=sha256(p_worker));
 IF p_days<1 OR p_days>30 THEN RAISE EXCEPTION 'retention' USING ERRCODE='22003'; END IF;
 SELECT x.* INTO q FROM platform.telegram_inbox x JOIN platform.telegram_integrations i ON i.id=x.integration_id
 WHERE (EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=i.organization_id AND o.is_test) OR (i.mode='live' AND i.webhook_state='configured' AND platform.customer_pilot_active(i.organization_id) AND NOT (x.payload ? 'callback_query')))
 AND i.mode=p_mode AND (p_mode='mock' AND p_allowed IS NULL OR x.user_id=ANY(p_allowed)) AND i.active AND i.worker_hash=sha256(p_worker) AND x.attempts<5 AND ((x.status='pending' AND x.available_at<=now()) OR (x.status='processing' AND x.lease_until<now()))
 AND NOT EXISTS(SELECT 1 FROM platform.telegram_inbox older WHERE older.integration_id=x.integration_id AND older.chat_id=x.chat_id AND older.status IN ('pending','processing') AND (older.created_at,older.id)<(x.created_at,x.id))
 ORDER BY x.created_at,x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED;
 IF q.id IS NULL THEN RETURN NULL;END IF;
 SELECT conversation_id INTO conv FROM platform.telegram_principals WHERE integration_id=q.integration_id AND chat_id=q.chat_id AND user_id=q.user_id;
 IF conv IS NULL THEN
 conv=p_conv;
 INSERT INTO platform.conversations(id,organization_id,customer_id,created_by,channel,is_test,expires_at) VALUES(conv,q.organization_id,p_customer,NULL,'telegram',EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=q.organization_id AND o.is_test),now()+make_interval(days=>p_days));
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
 WHERE (EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=i.organization_id AND o.is_test) OR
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
 WHERE q.capability=p_cap AND q.status='sending' AND q.lease_until>clock_timestamp() AND i.active AND i.mode=p_mode AND i.worker_hash=sha256(p_worker) AND (EXISTS(SELECT 1 FROM platform.organizations o WHERE o.id=i.organization_id AND o.is_test) OR (i.mode='live' AND i.webhook_state='configured' AND platform.customer_pilot_active(i.organization_id)))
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

UPDATE platform.service_metadata SET version=49 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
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

UPDATE platform.service_metadata SET version=48 WHERE singleton;
-- +goose StatementEnd
