// Package googleauth verifies Google Sign-In ID tokens (the web's Google button).
// Off unless GOOGLE_CLIENT_ID is set: New returns nil and the Google RPCs answer
// failed_precondition.
package googleauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Identity is the verified Google account behind an ID token.
type Identity struct {
	Sub   string // stable Google account id
	Email string // verified email, lowercased by the caller
	Name  string
}

// Verifier checks an ID token and returns who it belongs to.
type Verifier interface {
	Verify(ctx context.Context, idToken string) (Identity, error)
}

// ErrInvalid is returned for a token that is not valid for this client.
var ErrInvalid = errors.New("invalid google id token")

// New returns a Verifier for clientID, or nil when clientID is empty (disabled).
func New(clientID string) Verifier {
	if clientID == "" {
		return nil
	}
	return &tokenInfoVerifier{clientID: clientID, client: &http.Client{Timeout: 10 * time.Second},
		endpoint: "https://oauth2.googleapis.com/tokeninfo"}
}

// tokenInfoVerifier asks Google's tokeninfo endpoint to validate the token
// (signature, expiry) and checks the audience, issuer and email_verified itself.
type tokenInfoVerifier struct {
	clientID string
	client   *http.Client
	endpoint string
}

func (v *tokenInfoVerifier) Verify(ctx context.Context, idToken string) (Identity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.endpoint+"?id_token="+url.QueryEscape(idToken), nil)
	if err != nil {
		return Identity{}, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return Identity{}, fmt.Errorf("google tokeninfo: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Identity{}, ErrInvalid
	}
	var info struct {
		Aud           string `json:"aud"`
		Iss           string `json:"iss"`
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified string `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return Identity{}, fmt.Errorf("google tokeninfo: %w", err)
	}
	if info.Aud != v.clientID || (info.Iss != "accounts.google.com" && info.Iss != "https://accounts.google.com") ||
		info.Sub == "" || info.Email == "" || info.EmailVerified != "true" {
		return Identity{}, ErrInvalid
	}
	return Identity{Sub: info.Sub, Email: info.Email, Name: info.Name}, nil
}
