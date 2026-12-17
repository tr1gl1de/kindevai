-- KIN-514: an Owner's approval of the merge into dev is bound to what they reviewed: a fingerprint of the changes (head
-- commits and changed files) at the time of the decision. A later round (CI fix, review, conflict resolution) that
-- changes them makes the approval stale. '' = approved before this column existed (not bound).
ALTER TABLE approvals ADD COLUMN reviewed_fp TEXT NOT NULL DEFAULT '';
