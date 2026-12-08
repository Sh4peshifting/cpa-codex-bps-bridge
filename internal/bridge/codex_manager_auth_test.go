package bridge

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

func claimsToken(t *testing.T, claims map[string]any) string {
	t.Helper()
	return "fixture." + base64.RawURLEncoding.EncodeToString(encode(t, claims)) + ".fixture"
}

func TestCodexManagerTokenIdentityAndExpiry(t *testing.T) {
	cfg, err := parseSettings(nil)
	if err != nil || cfg.verifyMode != codexManagerMode {
		t.Fatalf("reference settings: %v", err)
	}
	now := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		name      string
		change    map[string]any
		tokenType string
		user      string
		expiry    int
		want      error
	}{
		{"earlier expiry wins", nil, "Bearer", "user-a", 90, nil},
		{"token expiry alone", nil, "bearer", "user-a", 0, nil},
		{"optional selected user", nil, "Bearer", "", 0, nil},
		{"wrong client", map[string]any{"client_id": "other"}, "Bearer", "user-a", 0, errTokenProof},
		{"wrong account", map[string]any{"chatgpt_account_id": "other"}, "Bearer", "user-a", 0, errTokenMismatch},
		{"wrong user", map[string]any{"chatgpt_user_id": "other"}, "Bearer", "user-a", 0, errTokenMismatch},
		{"missing expiry", map[string]any{"exp": nil}, "Bearer", "user-a", 0, errTokenProof},
		{"expired", map[string]any{"exp": now.Unix()}, "Bearer", "user-a", 0, errTokenExpired},
		{"unsupported token type", nil, "Proof", "user-a", 0, errTokenProof},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := map[string]any{"client_id": cfg.clientID, "exp": now.Unix() + 120, "https://api.openai.com/auth": map[string]string{
				"chatgpt_account_id": "tenant::cgpt=workspace-a", "user_id": "user-a",
			}}
			for key, value := range tc.change {
				claims[key] = value
			}
			token := tokenReply{Token: claimsToken(t, claims), Type: tc.tokenType, ExpiresIn: tc.expiry}
			expected := accountIdentity{Account: "workspace-a", User: tc.user, Workspace: "workspace-a"}
			expiry, err := verifyToken(t.Context(), nil, &cfg, token, expected, now)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error %v, want %v", err, tc.want)
			}
			if tc.want == nil {
				seconds := tc.expiry
				if seconds == 0 {
					seconds = 120
				}
				if expiry.Unix() != now.Unix()+int64(seconds) {
					t.Fatalf("expiry is %v", expiry)
				}
			}
		})
	}
}

func TestCodexManagerNativeIdentity(t *testing.T) {
	oldAccess := claimsToken(t, map[string]any{"user_id": "access-user"})
	oldID := claimsToken(t, map[string]any{"sub": "id-user", "chatgpt_account_id": "personal"})
	personal := codexManagerFileIdentity("personal", "", oldAccess, oldID)
	if personal != (accountIdentity{Account: "personal", User: "access-user", Workspace: "personal"}) {
		t.Fatalf("unexpected selected identity: %+v", personal)
	}
	workspace := codexManagerFileIdentity("", "tenant::ws=workspace-a", "", "")
	if workspace != (accountIdentity{Account: "workspace-a", Workspace: "workspace-a"}) || !workspace.usableFor(codexManagerMode) || workspace.usableFor("jwt") {
		t.Fatalf("unexpected workspace fallback: %+v", workspace)
	}
}
