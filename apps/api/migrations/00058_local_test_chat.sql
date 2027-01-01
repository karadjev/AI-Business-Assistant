-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION platform.local_test_chat_allowed(p_org uuid, p_conv uuid, p_model text)
RETURNS boolean LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path=pg_catalog,platform,pg_temp AS $$
 SELECT coalesce(
  p_org::text=current_setting('app.organization_id',true)
  AND platform.can_operate_orders(p_org)
  AND EXISTS (
   SELECT 1 FROM platform.conversations c
   JOIN platform.organizations o ON o.id=c.organization_id
   JOIN platform.commercial_subscriptions s ON s.organization_id=o.id
   JOIN platform.commercial_ai_approval a ON a.organization_id=o.id
   JOIN platform.active_legal e ON e.version=a.legal_version
   WHERE (c.organization_id,c.id)=(p_org,p_conv)
     AND c.channel='internal_chat' AND c.is_test AND o.is_test
     AND c.status='open' AND c.expires_at>statement_timestamp()
     AND s.agent_billing AND s.status='active'
     AND a.provider='qwen_local' AND a.model=p_model AND a.enabled
     AND a.expires_at>statement_timestamp())
  AND platform.agent_billing_allowed(p_org,'customer',NULL,statement_timestamp()),false)
$$;
REVOKE ALL ON FUNCTION platform.local_test_chat_allowed(uuid,uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.local_test_chat_allowed(uuid,uuid,text) TO aba_app;
UPDATE platform.service_metadata SET version=58 WHERE singleton;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION platform.local_test_chat_allowed(uuid,uuid,text);
UPDATE platform.service_metadata SET version=57 WHERE singleton;
