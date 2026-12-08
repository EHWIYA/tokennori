-- Run once as the owner of public.dashboard_latest, before wiring role credentials.
-- Create distinct LOGIN roles tokennori_writer and tokennori_viewer separately.
BEGIN;
REVOKE ALL ON TABLE public.dashboard_latest FROM PUBLIC, tokennori_writer, tokennori_viewer;
GRANT SELECT ON TABLE public.dashboard_latest TO tokennori_viewer;
CREATE SCHEMA IF NOT EXISTS tokennori_io;
REVOKE ALL ON SCHEMA tokennori_io FROM PUBLIC;
GRANT USAGE ON SCHEMA tokennori_io TO tokennori_writer;
CREATE OR REPLACE FUNCTION tokennori_io.put_snapshot(at_ts bigint, payload bytea)
RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
  WITH saved AS (
    INSERT INTO public.dashboard_latest(slot, observed_at, body) VALUES (1, at_ts, payload)
    ON CONFLICT (slot) DO UPDATE SET observed_at=excluded.observed_at, body=excluded.body
    WHERE excluded.observed_at > dashboard_latest.observed_at
       OR (excluded.observed_at = dashboard_latest.observed_at AND excluded.body = dashboard_latest.body)
    RETURNING slot
  ) SELECT EXISTS (SELECT 1 FROM saved)
$$;
REVOKE ALL ON FUNCTION tokennori_io.put_snapshot(bigint, bytea) FROM PUBLIC, tokennori_viewer;
GRANT EXECUTE ON FUNCTION tokennori_io.put_snapshot(bigint, bytea) TO tokennori_writer;
COMMIT;
