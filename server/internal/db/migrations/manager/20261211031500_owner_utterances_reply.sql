-- A terminal line keeps the end of the Agent's reply before it (#29254, docs/assistant/owner-utterances.md "Triage"):
-- what a short answer such as "ok" answers, which the triage reads with the line. The node reports it with the line
-- (at most 2 KiB) and the manager keeps at most 2,048 characters of it, masked; lines from before, Persona
-- conversations' lines and an older node's keep it empty. Only a column is added (expand-only: no new CHECK on a table
-- the release before has, scripts/ci/migration_contract_check.py).
ALTER TABLE owner_utterances ADD COLUMN IF NOT EXISTS reply text NOT NULL DEFAULT '';
