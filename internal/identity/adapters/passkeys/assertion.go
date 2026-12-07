package passkeys

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Assertions (navigator.credentials.get) for step-up (KIN-152); a discoverable sign-in (KIN-150) passes no
// allowed credentials. User verification is always required.

// withCredentials is the user as the library sees it during an assertion: its stored credentials.
type withCredentials struct {
	user
	creds []webauthn.Credential
}

func (u withCredentials) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func libraryCredential(p domain.Passkey) webauthn.Credential {
	c := webauthn.Credential{
		ID:              p.CredentialID,
		PublicKey:       p.PublicKey,
		AttestationType: p.AttestationType,
		Flags: webauthn.CredentialFlags{UserPresent: true, UserVerified: p.UserVerified,
			BackupEligible: p.BackupEligible, BackupState: p.BackupState},
		Authenticator: webauthn.Authenticator{AAGUID: p.AAGUID, SignCount: p.SignCount,
			Attachment: protocol.AuthenticatorAttachment(p.Attachment)},
	}
	for _, t := range p.Transports {
		c.Transport = append(c.Transport, protocol.AuthenticatorTransport(t))
	}
	return c
}

// RequestOptions returns {"publicKey": PublicKeyCredentialRequestOptions} for navigator.credentials.get().
func (c Ceremony) RequestOptions(rp domain.RelyingParty, challenge []byte, allow []domain.Passkey) (json.RawMessage, error) {
	w, err := c.relyingParty(rp)
	if err != nil {
		return nil, fmt.Errorf("webauthn config: %w", err)
	}
	withChallenge := func(o *protocol.PublicKeyCredentialRequestOptions) error {
		o.Challenge = challenge // the server-stored challenge, not one the library would make up
		o.Timeout = int(domain.StepUpChallengeTTL.Milliseconds())
		return nil
	}
	var assertion *protocol.CredentialAssertion
	if len(allow) == 0 {
		assertion, _, err = w.BeginDiscoverableLogin(withChallenge)
	} else {
		assertion, _, err = w.BeginLogin(withCredentials{creds: libraryCredentials(allow)}, withChallenge)
	}
	if err != nil {
		return nil, fmt.Errorf("begin login: %w", err)
	}
	return json.Marshal(assertion)
}

func libraryCredentials(keys []domain.Passkey) []webauthn.Credential {
	out := make([]webauthn.Credential, 0, len(keys))
	for _, p := range keys {
		out = append(out, libraryCredential(p))
	}
	return out
}

// VerifyAssertion verifies an assertion response (the PublicKeyCredential JSON from the browser) made by one of
// creds. The signature counter is returned, not judged: domain.CheckSignCount decides.
func (c Ceremony) VerifyAssertion(rp domain.RelyingParty, u app.PasskeyUser, challenge []byte, creds []domain.Passkey,
	response []byte) (domain.PasskeyAssertion, error) {
	w, err := c.relyingParty(rp)
	if err != nil {
		return domain.PasskeyAssertion{}, fmt.Errorf("webauthn config: %w", err)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		c.logger().Info("passkey assertion rejected", "stage", "parse", "err", detail(err))
		return domain.PasskeyAssertion{}, domain.ErrPasskeyInvalid
	}
	lib := libraryCredentials(creds)
	session := webauthn.SessionData{
		Challenge:            protocol.URLEncodedBase64(challenge).String(),
		RelyingPartyID:       rp.ID,
		UserID:               u.Handle,
		AllowedCredentialIDs: make([][]byte, 0, len(lib)),
		UserVerification:     protocol.VerificationRequired,
		Expires:              time.Time{}, // expiry is enforced by the challenge store
	}
	for _, l := range lib {
		session.AllowedCredentialIDs = append(session.AllowedCredentialIDs, l.ID)
	}
	if len(lib) == 0 {
		return domain.PasskeyAssertion{}, domain.ErrPasskeyInvalid
	}
	cred, err := w.ValidateLogin(withCredentials{user: user{u}, creds: lib}, session, parsed)
	if err != nil {
		c.logger().Info("passkey assertion rejected", "stage", "verify", "err", detail(err))
		return domain.PasskeyAssertion{}, domain.ErrPasskeyInvalid
	}
	return domain.PasskeyAssertion{CredentialID: cred.ID, SignCount: parsed.Response.AuthenticatorData.Counter,
		BackupState: cred.Flags.BackupState}, nil
}

// VerifyDiscoverable verifies a discoverable sign-in response (KIN-150): find resolves the presented credential id
// and user handle to the stored passkey and its account; then origin, RP ID hash, user presence and verification,
// backup flags and the signature are checked. Any failure, including find returning domain.ErrNotFound, is
// domain.ErrPasskeyInvalid; any other error of find (storage) is returned wrapped. The counter is returned unjudged.
func (c Ceremony) VerifyDiscoverable(rp domain.RelyingParty, challenge, response []byte,
	find func(credentialID, userHandle []byte) (app.PasskeyUser, domain.Passkey, error)) (domain.PasskeyAssertion, error) {
	w, err := c.relyingParty(rp)
	if err != nil {
		return domain.PasskeyAssertion{}, fmt.Errorf("webauthn config: %w", err)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		c.logger().Info("passkey sign-in rejected", "stage", "parse", "err", detail(err))
		return domain.PasskeyAssertion{}, domain.ErrPasskeyInvalid
	}
	var findErr error
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		u, p, err := find(rawID, userHandle)
		if err != nil {
			findErr = err
			return nil, err
		}
		return withCredentials{user: user{u}, creds: []webauthn.Credential{libraryCredential(p)}}, nil
	}
	session := webauthn.SessionData{
		Challenge:        protocol.URLEncodedBase64(challenge).String(),
		RelyingPartyID:   rp.ID,
		UserVerification: protocol.VerificationRequired,
		Expires:          time.Time{}, // expiry is enforced by the challenge store
	}
	cred, err := w.ValidateDiscoverableLogin(handler, session, parsed)
	if err != nil {
		if findErr != nil && !errors.Is(findErr, domain.ErrNotFound) { // a storage failure, not a bad credential
			return domain.PasskeyAssertion{}, fmt.Errorf("looking up the passkey: %w", findErr)
		}
		c.logger().Info("passkey sign-in rejected", "stage", "verify", "err", detail(err))
		return domain.PasskeyAssertion{}, domain.ErrPasskeyInvalid
	}
	return domain.PasskeyAssertion{CredentialID: cred.ID, SignCount: parsed.Response.AuthenticatorData.Counter,
		BackupState: cred.Flags.BackupState}, nil
}
