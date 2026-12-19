ALTER TABLE bus_identities
    DROP CONSTRAINT bus_identities_role_check,
    ADD CONSTRAINT bus_identities_roles_check CHECK (role IN ('manager', 'component')) NOT VALID;
