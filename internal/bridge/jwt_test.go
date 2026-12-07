package bridge

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestJWTProofBindsIssuerClientAndWorkspace(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/trusted-keys" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected key request %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		modulus := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
			{"kid": "key1", "kty": "RSA", "alg": "RS256", "use": "sig", "n": modulus, "e": "AQAB"},
		}})
	}))
	defer server.Close()
	cfg := settings{verifyMode: "jwt", issuer: server.URL, jwks: server.URL + "/trusted-keys", clientID: "allowed", audience: "api"}
	now := time.Now().Truncate(time.Second)
	account := accountIdentity{Account: "account", User: "user", Workspace: "workspace"}
	cases := []struct {
		field string
		value string
		want  error
	}{
		{"", "", nil},
		{"iss", "https://different.invalid", errTokenProof},
		{"client_id", "different", errTokenProof},
		{"azp", "different", errTokenProof},
		{"user_id", "different", errTokenMismatch},
		{"workspace_id", "", errTokenMismatch},
	}
	for _, tc := range cases {
		claims := jwt.MapClaims{"iss": cfg.issuer, "aud": cfg.audience, "sub": "subject", "exp": now.Add(time.Hour).Unix(),
			"client_id": cfg.clientID, "account_id": account.Account, "user_id": account.User, "workspace_id": account.Workspace}
		if tc.field != "" {
			claims[tc.field] = tc.value
		}
		signed := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		signed.Header["kid"], signed.Header["jku"] = "key1", server.URL+"/token-supplied-keys"
		raw, err := signed.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		proof := tokenReply{Type: "Bearer", Token: raw, ExpiresIn: 30}
		expires, err := verifyToken(t.Context(), server.Client(), &cfg, proof, account, now)
		if !errors.Is(err, tc.want) || tc.want == nil && !expires.Equal(now.Add(30*time.Second)) {
			t.Errorf("unexpected verification for %q: expires %v, err %v", tc.field, expires, err)
		}
	}
	for _, tc := range []struct {
		name, mode, selected, signedAccount, signedWorkspace string
		want                                                 error
	}{
		{"personal account", "account", "personal", "personal", "", nil},
		{"organization workspace", "account", "work", "work", "", nil},
		{"other workspace", "account", "work", "personal", "", errTokenMismatch},
		{"explicit conflict", "account", "work", "work", "other", errTokenMismatch},
		{"issuer with no mapping", "", "work", "work", "", errTokenMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := cfg
			profile.workspaceClaim = tc.mode
			selected := accountIdentity{Account: tc.selected, User: account.User, Workspace: tc.selected}
			claims := jwt.MapClaims{"iss": cfg.issuer, "aud": cfg.audience, "sub": "subject", "exp": now.Add(time.Hour).Unix(),
				"client_id": cfg.clientID, "https://api.openai.com/auth": map[string]string{
					"chatgpt_account_id": tc.signedAccount, "chatgpt_user_id": account.User, "workspace_id": tc.signedWorkspace,
				}}
			signed := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			signed.Header["kid"] = "key1"
			raw, err := signed.SignedString(key)
			if err != nil {
				t.Fatal(err)
			}
			_, err = verifySignedToken(t.Context(), server.Client(), &profile, raw, selected, now)
			if !errors.Is(err, tc.want) {
				t.Errorf("verification returned %v, want %v", err, tc.want)
			}
		})
	}
}
