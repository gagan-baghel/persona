CREATE TABLE web_bundle_pages (
    owner text NOT NULL,
    manager text NOT NULL,
    extension_id text NOT NULL,
    page_id text NOT NULL,
    activation_id text NOT NULL UNIQUE,
    page_revision text NOT NULL,
    snapshot jsonb NOT NULL CHECK (jsonb_typeof(snapshot) = 'object'),
    contents jsonb NOT NULL CHECK (jsonb_typeof(contents) = 'object'),
    review_job jsonb CHECK (jsonb_typeof(review_job) = 'object'),
    PRIMARY KEY (owner, manager, extension_id, page_id)
);

CREATE TABLE web_bundle_reviews (
    receipt_id text PRIMARY KEY,
    owner text NOT NULL,
    manager text NOT NULL,
    install_id text NOT NULL,
    extension_id text NOT NULL,
    page_id text NOT NULL,
    activation_id text NOT NULL,
    digest_d text NOT NULL,
    tier text NOT NULL CHECK (tier IN ('static', 'privileged')),
    action_contract jsonb NOT NULL CHECK (jsonb_typeof(action_contract) IN ('object', 'array', 'null')),
    backend_artifact_digest text NOT NULL,
    job_id text NOT NULL UNIQUE,
    machine_id text NOT NULL,
    session_id text NOT NULL,
    run_id text NOT NULL,
    verdict text NOT NULL CHECK (verdict IN ('PASS', 'HIGH_RISK', 'INCOMPLETE')),
    summary text NOT NULL,
    findings jsonb NOT NULL CHECK (jsonb_typeof(findings) = 'array'),
    failure text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX web_bundle_reviews_activation ON web_bundle_reviews (activation_id, created_at DESC, receipt_id DESC);

CREATE FUNCTION reject_web_bundle_review_edit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Web bundle review receipts are immutable';
END;
$$;

CREATE TRIGGER web_bundle_reviews_immutable BEFORE UPDATE OR DELETE ON web_bundle_reviews
FOR EACH ROW EXECUTE FUNCTION reject_web_bundle_review_edit();

CREATE TABLE web_bundle_grants (
    id text PRIMARY KEY,
    owner text NOT NULL,
    manager text NOT NULL,
    install_id text NOT NULL,
    extension_id text NOT NULL,
    page_id text NOT NULL,
    activation_id text NOT NULL,
    digest_d text NOT NULL,
    receipt_id text NOT NULL REFERENCES web_bundle_reviews (receipt_id),
    owner_device text NOT NULL,
    page_revision text NOT NULL,
    granted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz
);

CREATE UNIQUE INDEX web_bundle_grants_active ON web_bundle_grants (activation_id) WHERE revoked_at IS NULL;
