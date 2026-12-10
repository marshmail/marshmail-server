-- 000055: the project is renamed from Silopost to Marshmail. The drafts column
-- holding the X-Marshmail-Draft-Id value and its unique constraint drop the
-- old name, and the NOTIFY channels of jobs and events become marshmail_jobs
-- and marshmail_events (the server LISTENs on the new names).

ALTER TABLE drafts RENAME COLUMN silo_draft_id TO marshmail_draft_id;
ALTER TABLE drafts RENAME CONSTRAINT drafts_silo_draft_id_key TO drafts_marshmail_draft_id_key;

CREATE OR REPLACE FUNCTION jobs_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('marshmail_jobs', COALESCE(NEW.account_id::text, ''));
  RETURN NULL;
END
$$;

CREATE OR REPLACE FUNCTION events_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('marshmail_events', (SELECT max(seq) FROM new_rows)::text);
  RETURN NULL;
END
$$;
