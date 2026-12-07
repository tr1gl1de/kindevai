package domain

// PasskeyAssertion is the outcome of a verified WebAuthn assertion (KIN-152 step-up, KIN-150 sign-in): which
// credential signed, its signature counter and backup state. The counter rule is CheckSignCount.
type PasskeyAssertion struct {
	CredentialID []byte
	SignCount    uint32
	BackupState  bool
}
