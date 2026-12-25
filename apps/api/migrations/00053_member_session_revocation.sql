-- +goose Up
-- Revocation and the membership change must commit together, including changes
-- made by administrative services outside the team HTTP handler.
-- +goose StatementBegin
CREATE FUNCTION platform.revoke_changed_member_sessions() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,platform,pg_temp AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.role IS NOT DISTINCT FROM OLD.role
    AND NEW.can_manage_orders IS NOT DISTINCT FROM OLD.can_manage_orders THEN
  RETURN NEW;
 END IF;
 UPDATE platform.sessions SET revoked_at=clock_timestamp()
 WHERE user_id=OLD.user_id AND revoked_at IS NULL;
 RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION platform.revoke_changed_member_sessions() FROM PUBLIC;
CREATE TRIGGER member_session_revocation
AFTER UPDATE OF role,can_manage_orders OR DELETE ON platform.organization_members
FOR EACH ROW EXECUTE FUNCTION platform.revoke_changed_member_sessions();
UPDATE platform.service_metadata SET version=53 WHERE singleton;

-- +goose Down
DROP TRIGGER member_session_revocation ON platform.organization_members;
DROP FUNCTION platform.revoke_changed_member_sessions();
UPDATE platform.service_metadata SET version=52 WHERE singleton;
