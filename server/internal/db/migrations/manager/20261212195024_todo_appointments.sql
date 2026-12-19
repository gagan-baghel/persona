CREATE TABLE todo_appointments (
    installation text NOT NULL,
    installed_at timestamptz NOT NULL,
    external_ref text NOT NULL,
    binding text NOT NULL UNIQUE,
    approval_id text NOT NULL UNIQUE,
    todo_id text UNIQUE REFERENCES todos(id) ON DELETE SET NULL,
    PRIMARY KEY (installation, installed_at, external_ref)
);
