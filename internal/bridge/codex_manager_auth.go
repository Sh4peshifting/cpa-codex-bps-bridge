package bridge

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	errTokenProof    = errors.New("bps_credential_verification_failed")
	errTokenExpired  = errors.New("bps_credential_expired")
	errTokenMismatch = errors.New("bps_credential_identity_mismatch")
)

type codexManagerIdentity struct {
	Account   string `json:"chatgpt_account_id"`
	ChatUser  string `json:"chatgpt_user_id"`
	User      string `json:"user_id"`
	Workspace string `json:"workspace_id"`
}

type codexManagerClaims struct {
	codexManagerIdentity
	Auth     codexManagerIdentity `json:"https://api.openai.com/auth"`
	ClientID string               `json:"client_id"`
	Subject  string               `json:"sub"`
	Expires  int64                `json:"exp"`
}

func codexManagerTokenClaims(raw string) codexManagerClaims {
	_, rest, _ := strings.Cut(raw, ".")
	payload, _, _ := strings.Cut(rest, ".")
	decoded, err := base64.RawURLEncoding.DecodeString(payload)
	var claims codexManagerClaims
	if err != nil || json.Unmarshal(decoded, &claims) != nil {
		return codexManagerClaims{}
	}
	return claims
}

func (claims codexManagerClaims) accountID() string {
	return firstIdentity(scopedIdentity(claims.Account, "cgpt="), scopedIdentity(claims.Auth.Account, "cgpt="))
}

func (claims codexManagerClaims) userID() string {
	return firstIdentity(claims.ChatUser, claims.User, claims.Auth.ChatUser, claims.Auth.User, claims.Subject)
}

func firstIdentity(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func scopedIdentity(value, marker string) string {
	value = strings.TrimSpace(value)
	suffix := value
	if i := strings.LastIndex(value, "::"); i >= 0 {
		suffix = value[i+2:]
	}
	for _, segment := range strings.Split(suffix, "|") {
		if id, ok := strings.CutPrefix(strings.TrimSpace(segment), marker); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	if strings.Contains(value, "::") || strings.ContainsAny(value, "|=") || strings.HasPrefix(value, "import-sub-") {
		return ""
	}
	return value
}

func codexManagerFileIdentity(fileAccount, fileWorkspace, accessToken, idToken string) accountIdentity {
	access, identity := codexManagerTokenClaims(accessToken), codexManagerTokenClaims(idToken)
	account := firstIdentity(scopedIdentity(fileAccount, "cgpt="), access.accountID(), identity.accountID())
	workspace := firstIdentity(scopedIdentity(fileWorkspace, "ws="), scopedIdentity(access.Workspace, "ws="),
		scopedIdentity(access.Auth.Workspace, "ws="), scopedIdentity(identity.Workspace, "ws="), scopedIdentity(identity.Auth.Workspace, "ws="), account)
	return accountIdentity{Account: firstIdentity(account, workspace), User: firstIdentity(access.userID(), identity.userID()), Workspace: workspace}
}

// The default profile only calls this for a token just returned by its
// bundled HTTPS token endpoint after the PKCE exchange.
func verifyCodexManagerToken(token tokenReply, clientID string, expected accountIdentity, now time.Time) (time.Time, error) {
	claims := codexManagerTokenClaims(token.Token)
	if claims.ClientID == "" || claims.ClientID != clientID || claims.Expires == 0 {
		return time.Time{}, errTokenProof
	}
	if account := claims.accountID(); account == "" || account != expected.Account ||
		(expected.User != "" && claims.userID() != expected.User) ||
		firstIdentity(scopedIdentity(claims.Workspace, "ws="), scopedIdentity(claims.Auth.Workspace, "ws="), claims.accountID()) != expected.Workspace {
		return time.Time{}, errTokenMismatch
	}
	if claims.Expires <= now.Unix() {
		return time.Time{}, errTokenExpired
	}
	if seconds := int64(token.ExpiresIn); seconds > 0 && seconds < claims.Expires-now.Unix() {
		return time.Unix(now.Unix()+seconds, int64(now.Nanosecond())), nil
	}
	return time.Unix(claims.Expires, 0), nil
}
