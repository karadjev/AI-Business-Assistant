-- +goose Up
-- +goose StatementBegin
CREATE TABLE platform.commercial_ai_approval (
 organization_id uuid PRIMARY KEY REFERENCES platform.organizations(id),
 provider text NOT NULL CHECK(provider IN ('qwen_local','external')),
 model text NOT NULL CHECK(length(model) BETWEEN 1 AND 128),
 legal_version text NOT NULL REFERENCES platform.legal_editions(version),
 enabled boolean NOT NULL DEFAULT false,
 expires_at timestamptz NOT NULL CHECK(isfinite(expires_at)),
 local_day date, local_calls int NOT NULL DEFAULT 0 CHECK(local_calls BETWEEN 0 AND 40)
);
ALTER TABLE platform.commercial_ai_approval ENABLE ROW LEVEL SECURITY;
ALTER TABLE platform.commercial_ai_approval FORCE ROW LEVEL SECURITY;
CREATE POLICY migration_owner ON platform.commercial_ai_approval TO aba_migrator USING(true) WITH CHECK(true);
REVOKE ALL ON platform.commercial_ai_approval FROM PUBLIC,aba_app;
CREATE FUNCTION platform.commercial_ai_ready(p_org uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT EXISTS(SELECT 1 FROM platform.commercial_ai_approval a
 JOIN platform.organizations o ON o.id=a.organization_id
 JOIN platform.commercial_subscriptions s ON s.organization_id=o.id
 JOIN platform.active_legal e ON e.version=a.legal_version
 WHERE a.organization_id=p_org AND NOT o.is_test AND a.enabled AND a.expires_at>statement_timestamp()
 AND s.agent_billing AND s.status='active')
$$;
REVOKE ALL ON FUNCTION platform.commercial_ai_ready(uuid) FROM PUBLIC;

CREATE OR REPLACE FUNCTION platform.agent_owner(p_org uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT coalesce(p_org::text=current_setting('app.organization_id',true) AND platform.has_membership(p_org,true) AND (platform.is_test_org(p_org) OR platform.commercial_ai_ready(p_org)),false)
$$;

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
  WHERE m.organization_id=t.organization_id AND m.user_id=t.initiator AND m.role='owner' AND (((o.is_test OR platform.commercial_ai_ready(o.id)) AND t.action NOT IN ('workshop_inspect','workshop_reserve','workshop_release','workshop_consume')) OR platform.workshop_task_allowed(t.organization_id,t.id,t.action)))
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
 JOIN platform.organizations o ON o.id=t.organization_id AND (((o.is_test OR platform.commercial_ai_ready(o.id)) AND t.action NOT IN ('workshop_inspect','workshop_reserve','workshop_release','workshop_consume')) OR platform.workshop_task_allowed(t.organization_id,t.id,t.action))
 WHERE t.id=p_id AND t.status='running' AND q.agent_lease=p_lease AND q.status='processing'
 AND q.lease_until>clock_timestamp() AND t.deadline>clock_timestamp()
 AND platform.agent_billing_allowed(t.organization_id,t.agent_id,t.parent_id,clock_timestamp())
 AND (t.agent_id<>'marketing' OR t.action IN ('delegation.workshop_marketing','daily_review') OR EXISTS(SELECT 1 FROM platform.agent_approvals a WHERE a.task_id=t.id AND a.status='approved' AND a.expires_at>clock_timestamp()
 AND a.parameters_hash=encode(sha256(convert_to('{"action":"draft"}','UTF8')),'hex')))
$$;

CREATE OR REPLACE FUNCTION platform.llm_authorized(p_org uuid,p_conv uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT (p_org::text=current_setting('app.organization_id',true) AND platform.is_test_org(p_org) AND platform.can_operate_orders(p_org) AND (p_conv IS NULL OR EXISTS(SELECT 1 FROM platform.conversations WHERE organization_id=p_org AND id=p_conv))) OR platform.external_channel_scope(p_org,p_conv)
 OR (p_org::text=current_setting('app.organization_id',true) AND platform.commercial_ai_ready(p_org)
 AND EXISTS(SELECT 1 FROM platform.commercial_ai_approval a WHERE a.organization_id=p_org AND a.provider='external')
 AND ((platform.has_membership(p_org,true) AND (p_conv IS NULL OR EXISTS(
 SELECT 1 FROM platform.conversations WHERE organization_id=p_org AND id=p_conv)))
 OR platform.pilot_telegram_scope(p_org,p_conv) OR platform.channel_scope(p_org,p_conv)
 OR EXISTS(SELECT 1 FROM platform.agent_lease_task(
 NULLIF(current_setting('app.agent_task',true),'')::uuid,NULLIF(current_setting('app.agent_lease',true),'')::uuid) t
 WHERE t.organization_id=p_org AND (p_conv IS NULL OR p_conv=t.id)))) $$;

CREATE OR REPLACE FUNCTION platform.llm_reserve(p_org uuid,p_conv uuid,p_id uuid,p_amount bigint,p_in integer,p_out integer,p_attempts integer,p_rate_in bigint,p_rate_out bigint,p_model text,p_global_cap bigint,p_parallel integer,p_dialog_in integer,p_dialog_out integer,p_requests integer) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE global_row platform.llm_platform_budget; cfg platform.ai_settings; bucket platform.llm_usage; key text; ceiling bigint; day_key text; month_key text; BEGIN
 IF NOT coalesce(platform.llm_authorized(p_org,p_conv),false) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 IF p_amount<=0 OR p_amount<>ceil((p_in::numeric*p_attempts*p_rate_in+p_out::numeric*p_attempts*p_rate_out)/1000000)::bigint OR p_in NOT BETWEEN 1 AND 32000 OR p_out NOT BETWEEN 1 AND 32000 OR p_attempts NOT BETWEEN 1 AND 3 OR p_rate_in<=0 OR p_rate_out<=0 OR p_parallel NOT BETWEEN 1 AND 16 OR p_global_cap<=0 THEN RAISE EXCEPTION 'live budget denied' USING ERRCODE='23514';END IF;
 IF NOT platform.is_test_org(p_org) AND NOT EXISTS(SELECT 1 FROM platform.commercial_ai_approval
 WHERE organization_id=p_org AND provider='external' AND model=p_model AND enabled AND expires_at>clock_timestamp())
 THEN RAISE EXCEPTION 'provider not approved' USING ERRCODE='42501'; END IF;
 SELECT * INTO global_row FROM platform.llm_platform_budget WHERE singleton FOR UPDATE;
 IF global_row.kill_switch OR global_row.spent_microrub+global_row.reserved_microrub+p_amount>least(global_row.limit_microrub,p_global_cap) OR global_row.active_calls>=p_parallel THEN RAISE EXCEPTION 'platform budget denied' USING ERRCODE='23514';END IF;
 SELECT * INTO cfg FROM platform.ai_settings WHERE organization_id=p_org FOR UPDATE;
 IF cfg.organization_id IS NULL OR NOT cfg.live_enabled OR NOT cfg.auto_enabled OR p_amount>cfg.request_limit THEN RAISE EXCEPTION 'organization budget denied' USING ERRCODE='23514';END IF;
 day_key='day:'||to_char(now() AT TIME ZONE 'UTC','YYYY-MM-DD');month_key='month:'||to_char(now() AT TIME ZONE 'UTC','YYYY-MM');
 FOREACH key IN ARRAY ARRAY['dialog:'||p_conv::text,day_key,month_key] LOOP
 INSERT INTO platform.llm_usage(organization_id,window_key) VALUES(p_org,key) ON CONFLICT DO NOTHING;
 SELECT * INTO bucket FROM platform.llm_usage WHERE organization_id=p_org AND window_key=key FOR UPDATE;
 ceiling=CASE WHEN key=day_key THEN cfg.day_limit WHEN key=month_key THEN cfg.month_limit ELSE cfg.dialog_limit END;
 IF bucket.spent+bucket.reserved+p_amount>ceiling THEN RAISE EXCEPTION 'budget exhausted' USING ERRCODE='23514';END IF;
 IF key='dialog:'||p_conv::text AND (bucket.input_tokens+p_in*p_attempts>p_dialog_in OR bucket.output_tokens+p_out*p_attempts>p_dialog_out OR bucket.requests+p_attempts>p_requests) THEN RAISE EXCEPTION 'dialog token quota' USING ERRCODE='23514';END IF;
 UPDATE platform.llm_usage SET reserved=reserved+p_amount,input_tokens=input_tokens+p_in*p_attempts,output_tokens=output_tokens+p_out*p_attempts,requests=requests+p_attempts WHERE organization_id=p_org AND window_key=key;
 END LOOP;
 INSERT INTO platform.llm_reservations(id,organization_id,conversation_id,amount,input_cap,output_cap,attempts,rate_input,rate_output,model,day_key,month_key) VALUES(p_id,p_org,p_conv,p_amount,p_in,p_out,p_attempts,p_rate_in,p_rate_out,p_model,day_key,month_key);
 UPDATE platform.llm_platform_budget SET reserved_microrub=reserved_microrub+p_amount,active_calls=active_calls+1 WHERE singleton;
 END $$;

CREATE OR REPLACE FUNCTION platform.ai_set_settings(p_org uuid,p_request bigint,p_dialog bigint,p_day bigint,p_month bigint,p_live boolean,p_auto boolean,p_sending boolean,p_version bigint,p_event uuid) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE cap bigint; current_version bigint; BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT (platform.is_test_org(p_org) OR platform.commercial_ai_ready(p_org)) OR NOT platform.has_membership(p_org,true) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 SELECT limit_microrub INTO cap FROM platform.llm_platform_budget WHERE singleton FOR UPDATE;
 IF least(p_request,p_dialog,p_day,p_month)<0 OR greatest(p_request,p_dialog,p_day,p_month)>cap OR (p_live AND least(p_request,p_dialog,p_day,p_month)=0) THEN RAISE EXCEPTION 'budget not approved' USING ERRCODE='23514';END IF;
 INSERT INTO platform.ai_settings(organization_id) VALUES(p_org) ON CONFLICT DO NOTHING;
 SELECT version INTO current_version FROM platform.ai_settings WHERE organization_id=p_org FOR UPDATE;
 IF p_version<>current_version THEN RAISE EXCEPTION 'version conflict' USING ERRCODE='40001';END IF;
 UPDATE platform.ai_settings SET request_limit=p_request,dialog_limit=p_dialog,day_limit=p_day,month_limit=p_month,live_enabled=p_live,auto_enabled=p_auto,telegram_sending_enabled=p_sending,version=version+1,updated_at=now() WHERE organization_id=p_org;
 IF NOT p_auto THEN UPDATE platform.conversations SET control_mode='human',in_flight=NULL,lease_until=NULL,version=version+1,updated_at=now() WHERE organization_id=p_org AND status='open' AND control_mode='agent';END IF;
 INSERT INTO platform.ai_settings_events(id,organization_id,actor_id,kind) VALUES(p_event,p_org,platform.current_user_id(),'settings_changed');
 END $$;

-- Local calls do not spend an external budget. They require a separate quota
-- and a current worker lease on the same paid tenant. The lock also serializes
-- calls on the local inference socket.
CREATE FUNCTION platform.agent_local_admit(p_id uuid,p_lease uuid,p_model text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
DECLARE org uuid; today date:=(clock_timestamp() AT TIME ZONE 'UTC')::date;
BEGIN
 SELECT t.organization_id INTO org FROM platform.agent_lease_task(p_id,p_lease) t;
 IF org IS NULL OR NOT platform.commercial_ai_ready(org) THEN RETURN false; END IF;
 UPDATE platform.commercial_ai_approval SET local_calls=CASE WHEN local_day=today THEN local_calls+1 ELSE 1 END,
 local_day=today WHERE organization_id=org AND provider='qwen_local' AND model=p_model AND enabled
 AND expires_at>clock_timestamp() AND (local_day IS DISTINCT FROM today OR local_calls<40);
 RETURN FOUND;
END $$;
REVOKE ALL ON FUNCTION platform.agent_local_admit(uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.agent_local_admit(uuid,uuid,text) TO aba_app;

DO $$DECLARE tab text; BEGIN
 FOR tab IN SELECT unnest(ARRAY['agent_tasks','agent_executions','agent_approvals','agent_audit']) LOOP
  EXECUTE format('ALTER POLICY owner_read ON platform.%I USING(platform.agent_owner(organization_id))',tab);
 END LOOP;
END $$;
UPDATE platform.service_metadata SET version=57 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ DECLARE tab text; BEGIN
 IF EXISTS(SELECT 1 FROM platform.commercial_ai_approval) OR EXISTS(SELECT 1 FROM platform.agent_tasks t
 JOIN platform.organizations o ON o.id=t.organization_id WHERE NOT o.is_test)
 THEN RAISE EXCEPTION 'retain commercial agent evidence'; END IF;
 FOR tab IN SELECT unnest(ARRAY['agent_tasks','agent_executions','agent_approvals','agent_audit']) LOOP
  EXECUTE format('ALTER POLICY owner_read ON platform.%I USING(organization_id::text=current_setting(''app.organization_id'',true) AND platform.has_membership(organization_id,true) AND platform.is_test_org(organization_id))',tab);
 END LOOP;
END $$;
CREATE OR REPLACE FUNCTION platform.agent_owner(p_org uuid) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT coalesce(p_org::text=current_setting('app.organization_id',true) AND platform.has_membership(p_org,true) AND platform.is_test_org(p_org),false)
$$;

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

CREATE OR REPLACE FUNCTION platform.llm_authorized(p_org uuid, p_conv uuid)
 RETURNS boolean
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO 'pg_catalog', 'platform', 'pg_temp'
AS $$
 SELECT (p_org::text=current_setting('app.organization_id',true) AND platform.is_test_org(p_org) AND platform.can_operate_orders(p_org) AND (p_conv IS NULL OR EXISTS(SELECT 1 FROM platform.conversations WHERE organization_id=p_org AND id=p_conv))) OR platform.external_channel_scope(p_org,p_conv) $$;

CREATE OR REPLACE FUNCTION platform.llm_reserve(p_org uuid,p_conv uuid,p_id uuid,p_amount bigint,p_in integer,p_out integer,p_attempts integer,p_rate_in bigint,p_rate_out bigint,p_model text,p_global_cap bigint,p_parallel integer,p_dialog_in integer,p_dialog_out integer,p_requests integer) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE global_row platform.llm_platform_budget; cfg platform.ai_settings; bucket platform.llm_usage; key text; ceiling bigint; day_key text; month_key text; BEGIN
 IF NOT coalesce(platform.llm_authorized(p_org,p_conv),false) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 IF p_amount<=0 OR p_amount<>ceil((p_in::numeric*p_attempts*p_rate_in+p_out::numeric*p_attempts*p_rate_out)/1000000)::bigint OR p_in NOT BETWEEN 1 AND 32000 OR p_out NOT BETWEEN 1 AND 32000 OR p_attempts NOT BETWEEN 1 AND 3 OR p_rate_in<=0 OR p_rate_out<=0 OR p_parallel NOT BETWEEN 1 AND 16 OR p_global_cap<=0 THEN RAISE EXCEPTION 'live budget denied' USING ERRCODE='23514';END IF;
 SELECT * INTO global_row FROM platform.llm_platform_budget WHERE singleton FOR UPDATE;
 IF global_row.kill_switch OR global_row.spent_microrub+global_row.reserved_microrub+p_amount>least(global_row.limit_microrub,p_global_cap) OR global_row.active_calls>=p_parallel THEN RAISE EXCEPTION 'platform budget denied' USING ERRCODE='23514';END IF;
 SELECT * INTO cfg FROM platform.ai_settings WHERE organization_id=p_org FOR UPDATE;
 IF cfg.organization_id IS NULL OR NOT cfg.live_enabled OR NOT cfg.auto_enabled OR p_amount>cfg.request_limit THEN RAISE EXCEPTION 'organization budget denied' USING ERRCODE='23514';END IF;
 day_key='day:'||to_char(now() AT TIME ZONE 'UTC','YYYY-MM-DD');month_key='month:'||to_char(now() AT TIME ZONE 'UTC','YYYY-MM');
 FOREACH key IN ARRAY ARRAY['dialog:'||p_conv::text,day_key,month_key] LOOP
 INSERT INTO platform.llm_usage(organization_id,window_key) VALUES(p_org,key) ON CONFLICT DO NOTHING;
 SELECT * INTO bucket FROM platform.llm_usage WHERE organization_id=p_org AND window_key=key FOR UPDATE;
 ceiling=CASE WHEN key=day_key THEN cfg.day_limit WHEN key=month_key THEN cfg.month_limit ELSE cfg.dialog_limit END;
 IF bucket.spent+bucket.reserved+p_amount>ceiling THEN RAISE EXCEPTION 'budget exhausted' USING ERRCODE='23514';END IF;
 IF key='dialog:'||p_conv::text AND (bucket.input_tokens+p_in*p_attempts>p_dialog_in OR bucket.output_tokens+p_out*p_attempts>p_dialog_out OR bucket.requests+p_attempts>p_requests) THEN RAISE EXCEPTION 'dialog token quota' USING ERRCODE='23514';END IF;
 UPDATE platform.llm_usage SET reserved=reserved+p_amount,input_tokens=input_tokens+p_in*p_attempts,output_tokens=output_tokens+p_out*p_attempts,requests=requests+p_attempts WHERE organization_id=p_org AND window_key=key;
 END LOOP;
 INSERT INTO platform.llm_reservations(id,organization_id,conversation_id,amount,input_cap,output_cap,attempts,rate_input,rate_output,model,day_key,month_key) VALUES(p_id,p_org,p_conv,p_amount,p_in,p_out,p_attempts,p_rate_in,p_rate_out,p_model,day_key,month_key);
 UPDATE platform.llm_platform_budget SET reserved_microrub=reserved_microrub+p_amount,active_calls=active_calls+1 WHERE singleton;
 END $$;

CREATE OR REPLACE FUNCTION platform.ai_set_settings(p_org uuid,p_request bigint,p_dialog bigint,p_day bigint,p_month bigint,p_live boolean,p_auto boolean,p_sending boolean,p_version bigint,p_event uuid) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
 DECLARE cap bigint; current_version bigint; BEGIN
 IF p_org::text IS DISTINCT FROM current_setting('app.organization_id',true) OR NOT platform.is_test_org(p_org) OR NOT platform.has_membership(p_org,true) THEN RAISE EXCEPTION 'forbidden' USING ERRCODE='42501';END IF;
 SELECT limit_microrub INTO cap FROM platform.llm_platform_budget WHERE singleton FOR UPDATE;
 IF least(p_request,p_dialog,p_day,p_month)<0 OR greatest(p_request,p_dialog,p_day,p_month)>cap OR (p_live AND least(p_request,p_dialog,p_day,p_month)=0) THEN RAISE EXCEPTION 'budget not approved' USING ERRCODE='23514';END IF;
 INSERT INTO platform.ai_settings(organization_id) VALUES(p_org) ON CONFLICT DO NOTHING;
 SELECT version INTO current_version FROM platform.ai_settings WHERE organization_id=p_org FOR UPDATE;
 IF p_version<>current_version THEN RAISE EXCEPTION 'version conflict' USING ERRCODE='40001';END IF;
 UPDATE platform.ai_settings SET request_limit=p_request,dialog_limit=p_dialog,day_limit=p_day,month_limit=p_month,live_enabled=p_live,auto_enabled=p_auto,telegram_sending_enabled=p_sending,version=version+1,updated_at=now() WHERE organization_id=p_org;
 IF NOT p_auto THEN UPDATE platform.conversations SET control_mode='human',in_flight=NULL,lease_until=NULL,version=version+1,updated_at=now() WHERE organization_id=p_org AND status='open' AND control_mode='agent';END IF;
 INSERT INTO platform.ai_settings_events(id,organization_id,actor_id,kind) VALUES(p_event,p_org,platform.current_user_id(),'settings_changed');
 END $$;
DROP FUNCTION platform.agent_local_admit(uuid,uuid,text),platform.commercial_ai_ready(uuid);
DROP TABLE platform.commercial_ai_approval;
UPDATE platform.service_metadata SET version=56 WHERE singleton;
-- +goose StatementEnd
