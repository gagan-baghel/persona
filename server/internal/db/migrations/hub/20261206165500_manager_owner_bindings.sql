-- One-time hub-authoritative binding of a registered manager (assistant) to a
-- trusted sharing owner subject, enabling multi-account isolation without
-- per-conversation admin claims.
CREATE TABLE IF NOT EXISTS manager_owner_bindings (
 manager_id text PRIMARY KEY,
 issuer text NOT NULL,
 subject uuid NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 bound_by text NOT NULL,
 bound_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY (issuer, subject) REFERENCES owner_subjects(issuer, subject)
);
CREATE INDEX IF NOT EXISTS manager_owner_bindings_owner
 ON manager_owner_bindings (issuer, subject);

-- Action values match db.ManagerBindingAction* constants.
CREATE TABLE IF NOT EXISTS manager_owner_binding_audit (
 audit_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 issuer text NOT NULL,
 manager_id text NOT NULL,
 subject uuid NOT NULL,
 revision bigint NOT NULL CHECK (revision > 0),
 action text NOT NULL CHECK (action IN ('bound', 'rebound', 'binding_confirmed', 'unbound', 'manager_removed')),
 administrator text NOT NULL,
 reason text NOT NULL CHECK (length(trim(reason)) BETWEEN 1 AND 1000),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS manager_owner_binding_audit_manager
 ON manager_owner_binding_audit (issuer, manager_id, created_at DESC);

CREATE FUNCTION retire_manager_owner_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 WITH removed AS (
  DELETE FROM manager_owner_bindings
  WHERE manager_id = OLD.id
  RETURNING issuer, manager_id, subject, revision
 )
 INSERT INTO manager_owner_binding_audit (issuer, manager_id, subject, revision, action, administrator, reason)
 SELECT issuer, manager_id, subject, revision + 1, 'manager_removed', 'system', 'Manager removed from roster'
 FROM removed;
 RETURN OLD;
END $$;

CREATE TRIGGER manager_owner_binding_removed AFTER DELETE ON bus_identities
FOR EACH ROW EXECUTE FUNCTION retire_manager_owner_binding();
