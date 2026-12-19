CREATE TABLE IF NOT EXISTS upgrade_drill_entries (id int PRIMARY KEY, body text NOT NULL);
CREATE TABLE IF NOT EXISTS upgrade_drill_headers (id int PRIMARY KEY);
CREATE TABLE IF NOT EXISTS upgrade_drill_bodies (
    id int PRIMARY KEY REFERENCES upgrade_drill_headers,
    body text NOT NULL
);
