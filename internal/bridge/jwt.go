package bridge

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	errTokenProof    = errors.New("bps_credential_verification_failed")
	errTokenExpired  = errors.New("bps_credential_expired")
	errTokenMismatch = errors.New("bps_credential_identity_mismatch")
	errTokenVerifier = errors.New("bps_credential_verifier_unavailable")
)

type jwtClaims struct {
	jwt.RegisteredClaims
	ClientID        string `json:"client_id"`
	AuthorizedParty string `json:"azp"`
	accountIdentity
	Auth struct {
		Account   string `json:"chatgpt_account_id"`
		User      string `json:"chatgpt_user_id"`
		Workspace string `json:"workspace_id"`
	} `json:"https://api.openai.com/auth"`
}

func verifySignedToken(ctx context.Context, client *http.Client, cfg *settings, raw string, expected accountIdentity, now time.Time) (time.Time, error) {
	claims := &jwtClaims{}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}), jwt.WithStrictDecoding(),
		jwt.WithIssuer(cfg.issuer), jwt.WithAudience(cfg.audience), jwt.WithExpirationRequired(), jwt.WithTimeFunc(func() time.Time { return now }))
	_, err := parser.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		kid, _ := token.Header["kid"].(string)
		if kid == "" || len(kid) > 256 {
			return nil, errTokenProof
		}
		return signatureKey(ctx, client, cfg.jwks, kid)
	})
	if err != nil {
		switch {
		case errors.Is(err, errTokenVerifier):
			return time.Time{}, errTokenVerifier
		case errors.Is(err, jwt.ErrTokenExpired):
			return time.Time{}, errTokenExpired
		default:
			return time.Time{}, errTokenProof
		}
	}
	if claims.Subject == "" || (claims.ClientID == "" && claims.AuthorizedParty == "") ||
		(claims.ClientID != "" && claims.ClientID != cfg.clientID) ||
		(claims.AuthorizedParty != "" && claims.AuthorizedParty != cfg.clientID) {
		return time.Time{}, errTokenProof
	}
	for _, field := range []struct {
		top    *string
		nested string
	}{
		{&claims.Account, claims.Auth.Account}, {&claims.User, claims.Auth.User}, {&claims.Workspace, claims.Auth.Workspace},
	} {
		if *field.top == "" {
			*field.top = field.nested
		} else if field.nested != "" && field.nested != *field.top {
			return time.Time{}, errTokenMismatch
		}
	}
	// Only issuers configured with this claim contract use the signed account
	// ID as the workspace ID. An explicit conflicting value is never ignored.
	if cfg.workspaceClaim == "account" {
		if claims.Workspace != "" && claims.Workspace != claims.Account {
			return time.Time{}, errTokenMismatch
		}
		claims.Workspace = claims.Account
	}
	if !claims.accountIdentity.complete() || claims.accountIdentity != expected {
		return time.Time{}, errTokenMismatch
	}
	return claims.ExpiresAt.Time, nil
}

func signatureKey(ctx context.Context, client *http.Client, endpoint, kid string) (*rsa.PublicKey, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errTokenVerifier
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, errTokenVerifier
	}
	defer response.Body.Close()
	const limit = 128 << 10
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	var jwks struct {
		Keys []struct {
			ID   string `json:"kid"`
			Type string `json:"kty"`
			Use  string `json:"use"`
			Alg  string `json:"alg"`
			N    string `json:"n"`
			E    string `json:"e"`
		} `json:"keys"`
	}
	if err != nil || response.StatusCode != http.StatusOK || len(body) > limit || json.Unmarshal(body, &jwks) != nil || len(jwks.Keys) == 0 {
		return nil, errTokenVerifier
	}
	var key *rsa.PublicKey
	for _, item := range jwks.Keys {
		if item.ID != kid || item.Type != "RSA" || item.Use != "" && item.Use != "sig" || item.Alg != "" && item.Alg != "RS256" {
			continue
		}
		n, nErr := base64.RawURLEncoding.Strict().DecodeString(item.N)
		e, eErr := base64.RawURLEncoding.Strict().DecodeString(item.E)
		if key != nil || nErr != nil || eErr != nil || len(e) == 0 || len(e) > 4 || len(n) > 1024 {
			return nil, errTokenVerifier
		}
		modulus, exponent := new(big.Int).SetBytes(n), new(big.Int).SetBytes(e).Int64()
		if modulus.BitLen() < 2048 || exponent < 3 || exponent > 1<<31-1 || exponent%2 == 0 {
			return nil, errTokenVerifier
		}
		key = &rsa.PublicKey{N: modulus, E: int(exponent)}
	}
	if key == nil {
		return nil, errTokenProof
	}
	return key, nil
}
