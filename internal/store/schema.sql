CREATE TABLE requests (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    requester  text NOT NULL,
    device     text NOT NULL,
    minutes    int NOT NULL CHECK (minutes BETWEEN 1 AND 480),
    reason     text NOT NULL CHECK (reason <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    status     text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'cancelled')),
    decided_by text,
    decided_at timestamptz,
    note       text NOT NULL DEFAULT '',
    -- Nobody decides on their own request, whatever the program does.
    CHECK (status NOT IN ('approved', 'denied') OR (decided_by IS NOT NULL AND decided_by <> requester))
);
CREATE INDEX ON requests (requester, id DESC);
CREATE INDEX ON requests (id) WHERE status = 'pending';

CREATE TABLE grants (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_id bigint NOT NULL UNIQUE REFERENCES requests,
    username   text NOT NULL,
    device     text NOT NULL,
    starts_at  timestamptz NOT NULL,
    ends_at    timestamptz NOT NULL CHECK (ends_at > starts_at),
    removed_at timestamptz,
    removed_by text,
    CHECK ((removed_at IS NULL) = (removed_by IS NULL))
);
CREATE INDEX ON grants (username, device, ends_at);
CREATE INDEX ON grants (ends_at);

CREATE TABLE sessions (
    recording   text PRIMARY KEY,
    grant_id    bigint NOT NULL REFERENCES grants,
    username    text NOT NULL,
    device      text NOT NULL,
    vendor      text NOT NULL,
    site        text NOT NULL,
    from_addr   text NOT NULL,
    started_at  timestamptz NOT NULL,
    access_ends timestamptz NOT NULL,
    ended_at    timestamptz,
    reason      text,
    ended_by    text NOT NULL DEFAULT ''
);
CREATE INDEX ON sessions ((coalesce(ended_at, started_at)) DESC) WHERE reason IS NOT NULL;
