CREATE OR REPLACE FUNCTION events_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('silo_events', (SELECT max(seq) FROM new_rows)::text);
  RETURN NULL;
END
$$;

CREATE OR REPLACE FUNCTION jobs_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('silo_jobs', COALESCE(NEW.account_id::text, ''));
  RETURN NULL;
END
$$;

ALTER TABLE drafts RENAME CONSTRAINT drafts_marshmail_draft_id_key TO drafts_silo_draft_id_key;
ALTER TABLE drafts RENAME COLUMN marshmail_draft_id TO silo_draft_id;
