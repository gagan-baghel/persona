-- Allow audited renaming of trusted sharing owner subjects.
ALTER TABLE owner_enrollment_audit DROP CONSTRAINT IF EXISTS owner_enrollment_audit_action_check;
ALTER TABLE owner_enrollment_audit ADD CONSTRAINT owner_enrollment_audit_action_check
    CHECK (action IN ('subject_created', 'subject_renamed', 'enrolled', 'enrollment_confirmed', 'credential_revoked'));
