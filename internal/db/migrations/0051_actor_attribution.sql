ALTER TABLE activity
    ADD COLUMN actor_name text,
    ADD COLUMN actor_detail text;

ALTER TABLE comments
    ADD COLUMN actor_name text,
    ADD COLUMN actor_detail text;

ALTER TABLE documents
    ADD COLUMN actor_name text,
    ADD COLUMN actor_detail text;
