ALTER TABLE users DROP CONSTRAINT users_roles_check;
ALTER TABLE users ADD CONSTRAINT users_roles_check CHECK (roles <@ ARRAY['engineer', 'approver', 'operator', 'admin']);

-- Set for a password that an administrator gave out. The person must choose
-- their own before this time.
ALTER TABLE users ADD COLUMN password_expires_at timestamptz;

-- People signed in to the web app. The cookie itself is not kept, only its hash.
CREATE TABLE web_sessions (
    token_hash    bytea PRIMARY KEY,
    username      text NOT NULL REFERENCES users,
    ends_at       timestamptz NOT NULL,
    must_change   boolean NOT NULL -- until they choose their own password
);
CREATE INDEX ON web_sessions (username);
CREATE INDEX ON web_sessions (ends_at);

-- What administrators and imports changed. Rows are only ever added.
CREATE TABLE changes (
    id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at      timestamptz NOT NULL DEFAULT now(),
    by      text NOT NULL,
    action  text NOT NULL,
    subject text NOT NULL,
    fields  jsonb NOT NULL DEFAULT '[]'
);
CREATE FUNCTION changes_are_kept() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'the record of changes cannot be changed';
END $$;
CREATE TRIGGER kept BEFORE UPDATE OR DELETE OR TRUNCATE ON changes FOR EACH STATEMENT EXECUTE FUNCTION changes_are_kept();
