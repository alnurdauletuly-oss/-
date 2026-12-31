CREATE TABLE IF NOT EXISTS users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL UNIQUE,
    password_hash bytea NOT NULL,
    password_salt bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS google_subject text;
CREATE UNIQUE INDEX IF NOT EXISTS users_google_subject_idx ON users (google_subject);

CREATE TABLE IF NOT EXISTS auth_tokens (
    token_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose text NOT NULL CHECK (purpose IN ('verify', 'reset')),
    expires_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS auth_tokens_user_idx ON auth_tokens (user_id, purpose);
CREATE INDEX IF NOT EXISTS auth_tokens_expiry_idx ON auth_tokens (expires_at);

CREATE TABLE IF NOT EXISTS auth_rate_limits (
    key_hash bytea PRIMARY KEY,
    attempts integer NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS auth_rate_limits_expiry_idx ON auth_rate_limits (expires_at);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS sessions_expiry_idx ON sessions (expires_at);

CREATE TABLE IF NOT EXISTS google_auth_flows (
    state_hash bytea PRIMARY KEY,
    nonce text NOT NULL,
    verifier text NOT NULL,
    link_session bytea REFERENCES sessions(token_hash) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS google_auth_flows_expiry_idx ON google_auth_flows (expires_at);

CREATE TABLE IF NOT EXISTS events (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 90),
    event_date date NOT NULL,
    event_time time(0) NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (user_id, id)
);

CREATE INDEX IF NOT EXISTS events_calendar_idx ON events (user_id, event_date, event_time, id);

CREATE TABLE IF NOT EXISTS planner_preferences (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    task_order text NOT NULL CHECK (task_order IN ('priority', 'added', 'name', 'manual'))
);

CREATE TABLE IF NOT EXISTS tasks (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    task_date date NOT NULL,
    task_time time(0),
    parent_id text CHECK (parent_id <> id),
    project text NOT NULL DEFAULT '' CHECK (char_length(project) <= 60),
    priority smallint NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 2),
    done boolean NOT NULL DEFAULT false,
    done_late boolean NOT NULL DEFAULT false CHECK (NOT done_late OR done),
    featured boolean NOT NULL DEFAULT false,
    featured_date date GENERATED ALWAYS AS (CASE WHEN featured THEN task_date END) STORED,
    manual_order bigint CHECK (manual_order BETWEEN 0 AND 9007199254740991),
    copied_from_task_id text,
    added_order bigint GENERATED ALWAYS AS IDENTITY,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (user_id, id),
    UNIQUE (user_id, id, task_date),
    UNIQUE (user_id, featured_date) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (user_id, parent_id, task_date) REFERENCES tasks (user_id, id, task_date)
        DEFERRABLE INITIALLY DEFERRED
);

CREATE INDEX IF NOT EXISTS tasks_added_idx ON tasks (user_id, added_order);

CREATE TABLE IF NOT EXISTS goals (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id text NOT NULL,
    details jsonb NOT NULL,
    added_order bigint GENERATED ALWAYS AS IDENTITY,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS goal_steps (
    user_id uuid NOT NULL,
    goal_id text NOT NULL,
    id text NOT NULL,
    text text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 100),
    scheduled_date date,
    done boolean NOT NULL DEFAULT false,
    completed_date date CHECK (completed_date IS NULL OR done),
    milestone boolean,
    added_order bigint GENERATED ALWAYS AS IDENTITY,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (user_id, goal_id, id),
    FOREIGN KEY (user_id, goal_id) REFERENCES goals (user_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS goal_steps_calendar_idx ON goal_steps (user_id, scheduled_date)
    WHERE scheduled_date IS NOT NULL;

CREATE TABLE IF NOT EXISTS imported_goal_records (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    goal_id text NOT NULL,
    step_id text NOT NULL,
    PRIMARY KEY (user_id, goal_id, step_id)
);

CREATE TABLE IF NOT EXISTS imported_planner_records (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    record_kind text NOT NULL CHECK (record_kind IN ('event', 'task')),
    legacy_id text NOT NULL,
    PRIMARY KEY (user_id, record_kind, legacy_id)
);

CREATE TABLE IF NOT EXISTS habits (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id text NOT NULL,
    name text NOT NULL,
    days smallint[] NOT NULL CHECK (days <@ ARRAY[0,1,2,3,4,5,6]::smallint[]),
    created_date date,
    color text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    trigger text NOT NULL DEFAULT '',
    done_dates date[] NOT NULL DEFAULT '{}',
    paused_dates date[] NOT NULL DEFAULT '{}',
    added_order bigint GENERATED ALWAYS AS IDENTITY,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS imported_habit_records (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    habit_id text NOT NULL,
    PRIMARY KEY (user_id, habit_id)
);

ALTER TABLE habits ADD COLUMN IF NOT EXISTS workspace_order integer;

CREATE SEQUENCE IF NOT EXISTS journal_entry_versions AS bigint;

CREATE TABLE IF NOT EXISTS journal_entries (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    entry_date date NOT NULL,
    details jsonb NOT NULL,
    version bigint NOT NULL DEFAULT nextval('journal_entry_versions') CHECK (version > 0),
    PRIMARY KEY (user_id, entry_date)
);

CREATE TABLE IF NOT EXISTS imported_journal_records (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    entry_date date NOT NULL,
    PRIMARY KEY (user_id, entry_date)
);

CREATE TABLE IF NOT EXISTS workspace_extras (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    data jsonb NOT NULL
);

CREATE TABLE IF NOT EXISTS imported_workspace_records (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    section text NOT NULL,
    legacy_id text NOT NULL,
    PRIMARY KEY (user_id, section, legacy_id)
);

CREATE TABLE IF NOT EXISTS note_files (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id text NOT NULL,
    body bytea NOT NULL CHECK (octet_length(body) <= 104857600),
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS analytics_events (
    id uuid PRIMARY KEY,
    visitor uuid NOT NULL,
    visit uuid NOT NULL,
    site text NOT NULL,
    section text NOT NULL,
    kind text NOT NULL,
    seconds integer NOT NULL CHECK (seconds BETWEEN 0 AND 60),
    bridge uuid,
    device text NOT NULL,
    source text NOT NULL,
    occurred bigint NOT NULL
);

CREATE INDEX IF NOT EXISTS analytics_events_occurred_idx ON analytics_events (occurred, id);

CREATE TABLE IF NOT EXISTS support_reports (
    id uuid PRIMARY KEY,
    report_number bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    kind text NOT NULL CHECK (kind IN ('bug','question','idea')),
    section text NOT NULL DEFAULT '',
    subject text NOT NULL CHECK (char_length(subject) BETWEEN 4 AND 100),
    message text NOT NULL CHECK (char_length(message) BETWEEN 10 AND 2000),
    reply_email text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'new' CHECK (status IN ('new','work','closed')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS support_reports_kind_idx ON support_reports (kind, report_number DESC);

-- Pilot metadata, additive for databases initialized before this feature.
ALTER TABLE analytics_events ADD COLUMN IF NOT EXISTS pilot_account uuid REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE analytics_events ADD COLUMN IF NOT EXISTS pilot_key text NOT NULL DEFAULT '';
ALTER TABLE analytics_events ADD COLUMN IF NOT EXISTS pilot_sequence integer NOT NULL DEFAULT 0;
ALTER TABLE analytics_events ADD COLUMN IF NOT EXISTS pilot_retries integer NOT NULL DEFAULT 0;
ALTER TABLE google_auth_flows ADD COLUMN IF NOT EXISTS pilot_context text NOT NULL DEFAULT '';

ALTER TABLE analytics_events ADD COLUMN IF NOT EXISTS utm_source text NOT NULL DEFAULT '';
ALTER TABLE analytics_events ADD COLUMN IF NOT EXISTS utm_campaign text NOT NULL DEFAULT '';
ALTER TABLE analytics_events ADD COLUMN IF NOT EXISTS utm_content text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS support_status_audit (
    audit_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    report_id uuid NOT NULL REFERENCES support_reports(id) ON DELETE CASCADE,
    actor text NOT NULL,
    previous_status text NOT NULL CHECK (previous_status IN ('new','work','closed')),
    new_status text NOT NULL CHECK (new_status IN ('new','work','closed')),
    occurred_at timestamptz NOT NULL DEFAULT now()
);
