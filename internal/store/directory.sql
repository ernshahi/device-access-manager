-- People are turned off rather than deleted, so that the history keeps its meaning.
CREATE TABLE users (
    name           text PRIMARY KEY CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    roles          text[] NOT NULL DEFAULT '{}' CHECK (roles <@ ARRAY['engineer', 'approver', 'operator']),
    authorized_key text NOT NULL DEFAULT '',
    password_hash  text NOT NULL DEFAULT '',
    company_id     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    turned_off_at  timestamptz
);
CREATE UNIQUE INDEX ON users (company_id) WHERE company_id <> '';

CREATE TABLE teams (
    name        text PRIMARY KEY CHECK (btrim(name) <> ''),
    all_devices boolean NOT NULL DEFAULT false
);

CREATE TABLE team_members (
    team     text NOT NULL REFERENCES teams ON UPDATE CASCADE ON DELETE CASCADE,
    username text NOT NULL REFERENCES users,
    PRIMARY KEY (team, username)
);

-- Like people, devices are turned off rather than deleted. A device without an
-- owner is decided on by the teams for all devices.
CREATE TABLE devices (
    name          text PRIMARY KEY CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    vendor        text NOT NULL DEFAULT '',
    site          text NOT NULL DEFAULT '',
    owner         text REFERENCES teams ON UPDATE CASCADE ON DELETE SET NULL,
    address       text NOT NULL,
    username      text NOT NULL,
    host_key      text NOT NULL,
    sealed_password bytea NOT NULL, -- encrypted by the gateway; the key is not in the database
    created_at    timestamptz NOT NULL DEFAULT now(),
    turned_off_at timestamptz
);
CREATE INDEX ON devices (owner);

-- The gateway keeps a copy of people, teams and devices, and reads
-- them again when this number changes. The database counts, so that no change can be missed.
CREATE TABLE directory_version (version bigint NOT NULL);
INSERT INTO directory_version VALUES (1);
CREATE FUNCTION directory_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE directory_version SET version = version + 1;
    RETURN NULL;
END $$;
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON users FOR EACH STATEMENT EXECUTE FUNCTION directory_changed();
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON teams FOR EACH STATEMENT EXECUTE FUNCTION directory_changed();
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON team_members FOR EACH STATEMENT EXECUTE FUNCTION directory_changed();
CREATE TRIGGER changed AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON devices FOR EACH STATEMENT EXECUTE FUNCTION directory_changed();
