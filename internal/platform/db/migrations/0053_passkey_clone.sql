-- identity context (KIN-150): a passkey whose signature counter did not advance at sign-in is marked as a suspected
-- clone; it never signs in again (the user revokes it and registers a new one).
ALTER TABLE webauthn_credentials ADD COLUMN suspected_clone_at TEXT;
