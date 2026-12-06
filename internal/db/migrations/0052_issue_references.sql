CREATE TABLE issue_references (
    issue_id     uuid NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    reference_id uuid NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    PRIMARY KEY (issue_id, reference_id)
);
CREATE INDEX issue_references_target_idx ON issue_references(reference_id);
