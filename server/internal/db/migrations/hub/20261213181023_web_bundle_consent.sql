ALTER TABLE web_bundle_grants ALTER COLUMN receipt_id DROP NOT NULL;

CREATE TABLE web_bundle_consents (
    owner text NOT NULL,
    manager text NOT NULL,
    install_id text NOT NULL,
    extension_id text NOT NULL,
    page_id text NOT NULL,
    consent_digest text CHECK (consent_digest ~ '^[0-9a-f]{64}$'),
    provenance text CHECK (provenance IN ('official_signed', 'third_party_signed', 'unsigned')),
    revoked_at timestamptz,
    PRIMARY KEY (owner, manager, install_id, extension_id, page_id),
    CHECK (revoked_at IS NOT NULL OR (consent_digest IS NOT NULL AND provenance IS NOT NULL))
);

INSERT INTO web_bundle_consents (owner, manager, install_id, extension_id, page_id, revoked_at)
SELECT owner, manager, install_id, extension_id, page_id, max(revoked_at)
FROM web_bundle_grants
GROUP BY owner, manager, install_id, extension_id, page_id
HAVING bool_and(revoked_at IS NOT NULL);
