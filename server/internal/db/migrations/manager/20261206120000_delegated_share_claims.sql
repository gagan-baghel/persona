-- Pending-claim intents and reconciled candidates for newly created delegated
-- Agent sessions, plus plan-card creator provenance for cross-owner checks.
CREATE TABLE IF NOT EXISTS session_share_claim_intents (
 creation_id text PRIMARY KEY,
 machine_id text NOT NULL,
 issuer text NOT NULL,
 candidate_subject uuid NOT NULL,
 assignment_generation text NOT NULL,
 incarnation text NOT NULL UNIQUE,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS session_share_claim_candidates (
 machine_id text NOT NULL,
 session_id text NOT NULL,
 issuer text NOT NULL,
 candidate_subject uuid NOT NULL,
 incarnation text NOT NULL,
 assignment_generation text NOT NULL,
 creation_id text NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (machine_id, session_id),
 UNIQUE (machine_id, creation_id)
);
CREATE INDEX IF NOT EXISTS session_share_claim_candidates_subject
 ON session_share_claim_candidates (issuer, candidate_subject);

CREATE TABLE IF NOT EXISTS task_plan_share_origins (
 plan_id text PRIMARY KEY,
 issuer text NOT NULL,
 owner_subject uuid NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE session_attribution_audit
 ADD COLUMN IF NOT EXISTS actor_kind text NOT NULL DEFAULT 'admin' CHECK (actor_kind IN ('admin', 'candidate_device')),
 ADD COLUMN IF NOT EXISTS credential_id text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS binding_revision bigint NOT NULL DEFAULT 0;

-- Preserve existing direct ownership reconciliation unchanged, and reconcile
-- candidate intents into session_share_claim_candidates only when the session
-- does not already have immutable ownership.
CREATE OR REPLACE FUNCTION reconcile_session_creation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.creation_id <> '' AND NEW.incarnation <> '' THEN
  INSERT INTO session_creation_receipts(machine_id,session_id,creation_id,incarnation)
  VALUES(NEW.machine_id,NEW.session_id,NEW.creation_id,NEW.incarnation)
  ON CONFLICT(machine_id,session_id) DO NOTHING;

  INSERT INTO session_share_ownership(machine_id,session_id,issuer,owner_subject,incarnation,assignment_generation,creation_id)
  SELECT NEW.machine_id,NEW.session_id,i.issuer,i.owner_subject,i.incarnation,i.assignment_generation,i.creation_id
  FROM session_creation_intents i JOIN session_creation_receipts r
   ON r.machine_id=i.machine_id AND r.creation_id=i.creation_id AND r.incarnation=i.incarnation
  WHERE i.machine_id=NEW.machine_id AND i.creation_id=NEW.creation_id AND i.incarnation=NEW.incarnation AND r.session_id=NEW.session_id
  ON CONFLICT(machine_id,session_id) DO NOTHING;

  INSERT INTO session_share_claim_candidates(machine_id,session_id,issuer,candidate_subject,incarnation,assignment_generation,creation_id)
  SELECT NEW.machine_id,NEW.session_id,i.issuer,i.candidate_subject,i.incarnation,i.assignment_generation,i.creation_id
  FROM session_share_claim_intents i JOIN session_creation_receipts r
   ON r.machine_id=i.machine_id AND r.creation_id=i.creation_id AND r.incarnation=i.incarnation
  WHERE i.machine_id=NEW.machine_id AND i.creation_id=NEW.creation_id AND i.incarnation=NEW.incarnation AND r.session_id=NEW.session_id
   AND NOT EXISTS (SELECT 1 FROM session_share_ownership o WHERE o.machine_id=NEW.machine_id AND o.session_id=NEW.session_id)
  ON CONFLICT(machine_id,session_id) DO NOTHING;
 END IF;
 RETURN NEW;
END $$;
