// Package passkeys adapts github.com/go-webauthn/webauthn to the identity app's PasskeyCeremony port. All
// WebAuthn parsing and cryptography (CBOR, COSE keys, attestation, RP ID hash, origin, flags) happens here, in the
// library; nothing else in the code base imports it.
package passkeys

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Ceremony runs WebAuthn registration and sign-in with the platform's fixed policy: attestation none, discoverable
// credential (residentKey required), user verification required, algorithms ES256, EdDSA, RS256.
type Ceremony struct {
	DisplayName string       // RP name shown by the authenticator; "Kindevai" when empty
	Logger      *slog.Logger // optional; library error details are logged, never returned to clients
}

var credentialParams = []protocol.CredentialParameter{
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgEdDSA},
	{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgRS256},
}

func (c Ceremony) relyingParty(rp domain.RelyingParty) (*webauthn.WebAuthn, error) {
	name := c.DisplayName
	if name == "" {
		name = "Kindevai"
	}
	return webauthn.New(&webauthn.Config{
		RPID:                  rp.ID,
		RPDisplayName:         name,
		RPOrigins:             rp.Origins,
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			RequireResidentKey: protocol.ResidentKeyRequired(),
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{
			Registration: webauthn.TimeoutConfig{Timeout: domain.RegisterChallengeTTL},
			Login:        webauthn.TimeoutConfig{Timeout: domain.LoginChallengeTTL, TimeoutUVD: domain.LoginChallengeTTL},
		},
	})
}

// user is the account as the library sees it; creds is the one credential being asserted at sign-in.
type user struct {
	app.PasskeyUser
	creds []webauthn.Credential
}

func (u user) WebAuthnID() []byte                         { return u.Handle }
func (u user) WebAuthnName() string                       { return u.Name }
func (u user) WebAuthnDisplayName() string                { return u.Name }
func (u user) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// credential is a stored passkey as the library verifies an assertion with it.
func credential(p domain.Passkey) webauthn.Credential {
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

// AssertionOptions returns {"publicKey": PublicKeyCredentialRequestOptions} for navigator.credentials.get() of a
// discoverable sign-in: no allowCredentials (the authenticator offers its passkeys for the RP), user verification
// required. The same options serve the button and conditional mediation (autofill); the browser picks the mode.
func (c Ceremony) AssertionOptions(rp domain.RelyingParty, challenge []byte) (json.RawMessage, error) {
	w, err := c.relyingParty(rp)
	if err != nil {
		return nil, fmt.Errorf("webauthn config: %w", err)
	}
	withChallenge := func(o *protocol.PublicKeyCredentialRequestOptions) error {
		o.Challenge = challenge
		return nil
	}
	assertion, _, err := w.BeginDiscoverableLogin(withChallenge)
	if err != nil {
		return nil, fmt.Errorf("begin login: %w", err)
	}
	return json.Marshal(struct {
		PublicKey protocol.PublicKeyCredentialRequestOptions `json:"publicKey"`
	}{assertion.Response})
}

// VerifyAssertion verifies a sign-in response (the PublicKeyCredential JSON from navigator.credentials.get()):
// find resolves the presented credential id and user handle to the stored passkey and its account; then origin,
// RP ID hash, user presence and verification, backup flags and the signature are checked. Any failure, including
// find returning domain.ErrNotFound, is domain.ErrPasskeyInvalid; any other error of find is returned wrapped. The signature counter is returned unjudged: the caller applies the clone rule.
func (c Ceremony) VerifyAssertion(rp domain.RelyingParty, challenge, response []byte,
	find func(credentialID, userHandle []byte) (app.PasskeyUser, domain.Passkey, error)) (app.PasskeyAssertion, error) {
	w, err := c.relyingParty(rp)
	if err != nil {
		return app.PasskeyAssertion{}, fmt.Errorf("webauthn config: %w", err)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		c.logger().Info("passkey sign-in rejected", "stage", "parse", "err", detail(err))
		return app.PasskeyAssertion{}, domain.ErrPasskeyInvalid
	}
	var found domain.Passkey
	var findErr error
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		u, p, err := find(rawID, userHandle)
		if err != nil {
			findErr = err
			return nil, err
		}
		found = p
		return user{PasskeyUser: u, creds: []webauthn.Credential{credential(p)}}, nil
	}
	session := webauthn.SessionData{
		Challenge:        protocol.URLEncodedBase64(challenge).String(),
		RelyingPartyID:   rp.ID,
		UserVerification: protocol.VerificationRequired,
		Expires:          time.Time{}, // expiry is enforced by the challenge store
	}
	if _, err := w.ValidateDiscoverableLogin(handler, session, parsed); err != nil {
		if findErr != nil && !errors.Is(findErr, domain.ErrNotFound) { // a storage failure, not a bad credential
			return app.PasskeyAssertion{}, fmt.Errorf("looking up the passkey: %w", findErr)
		}
		c.logger().Info("passkey sign-in rejected", "stage", "verify", "err", detail(err))
		return app.PasskeyAssertion{}, domain.ErrPasskeyInvalid
	}
	return app.PasskeyAssertion{Passkey: found, SignCount: parsed.Response.AuthenticatorData.Counter}, nil
}

// CreationOptions returns {"publicKey": PublicKeyCredentialCreationOptions} for navigator.credentials.create().
func (c Ceremony) CreationOptions(rp domain.RelyingParty, u app.PasskeyUser, challenge []byte,
	exclude []domain.Passkey) (json.RawMessage, error) {
	w, err := c.relyingParty(rp)
	if err != nil {
		return nil, fmt.Errorf("webauthn config: %w", err)
	}
	excl := make([]protocol.CredentialDescriptor, 0, len(exclude))
	for _, p := range exclude {
		d := protocol.CredentialDescriptor{Type: protocol.PublicKeyCredentialType, CredentialID: p.CredentialID}
		for _, t := range p.Transports {
			d.Transport = append(d.Transport, protocol.AuthenticatorTransport(t))
		}
		excl = append(excl, d)
	}
	withChallenge := func(o *protocol.PublicKeyCredentialCreationOptions) error {
		o.Challenge = challenge // the server-stored challenge, not one the library would make up
		return nil
	}
	creation, _, err := w.BeginRegistration(user{PasskeyUser: u}, webauthn.WithCredentialParameters(credentialParams),
		webauthn.WithExclusions(excl), withChallenge)
	if err != nil {
		return nil, fmt.Errorf("begin registration: %w", err)
	}
	return json.Marshal(creation)
}

// VerifyCreation verifies an attestation response (the PublicKeyCredential JSON from the browser).
func (c Ceremony) VerifyCreation(rp domain.RelyingParty, u app.PasskeyUser, challenge []byte,
	response []byte) (domain.Passkey, error) {
	w, err := c.relyingParty(rp)
	if err != nil {
		return domain.Passkey{}, fmt.Errorf("webauthn config: %w", err)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		c.logger().Info("passkey registration rejected", "stage", "parse", "err", detail(err))
		return domain.Passkey{}, domain.ErrPasskeyInvalid
	}
	session := webauthn.SessionData{
		Challenge:        protocol.URLEncodedBase64(challenge).String(),
		RelyingPartyID:   rp.ID,
		UserID:           u.Handle,
		UserVerification: protocol.VerificationRequired,
		CredParams:       credentialParams,
		Expires:          time.Time{}, // expiry is enforced by the challenge store
	}
	cred, err := w.CreateCredential(user{PasskeyUser: u}, session, parsed)
	if err != nil {
		c.logger().Info("passkey registration rejected", "stage", "verify", "err", detail(err))
		return domain.Passkey{}, domain.ErrPasskeyInvalid
	}
	p := domain.Passkey{
		CredentialID:    cred.ID,
		PublicKey:       cred.PublicKey,
		AttestationType: cred.AttestationType,
		SignCount:       cred.Authenticator.SignCount,
		AAGUID:          cred.Authenticator.AAGUID,
		Attachment:      string(cred.Authenticator.Attachment),
		UserVerified:    cred.Flags.UserVerified,
		BackupEligible:  cred.Flags.BackupEligible,
		BackupState:     cred.Flags.BackupState,
	}
	for _, t := range cred.Transport {
		p.Transports = append(p.Transports, string(t))
	}
	return p, nil
}

// detail is the library's error with its developer details (never key material) for the server log.
func detail(err error) string {
	if pe, ok := err.(*protocol.Error); ok { //nolint:errorlint // the library returns *protocol.Error unwrapped
		return pe.Type + ": " + pe.Details + " " + pe.DevInfo
	}
	return err.Error()
}

func (c Ceremony) logger() *slog.Logger {
	if c.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return c.Logger
}
