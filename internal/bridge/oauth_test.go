package bridge

import "testing"

func TestDeviceAuthorizationErrorEnvelopes(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"error":"authorization_pending","error_description":"private details"}`, "authorization_pending"},
		{`{"error_code":"deviceauth_disabled","code":"other","error":{"error_code":"other"}}`, "deviceauth_disabled"},
		{`{"error":{"error_code":"slow_down","code":"other"}}`, "slow_down"},
		{`{"error":{"code":"deviceauth_authorization_pending"}}`, "deviceauth_authorization_pending"},
		{`{"code":"expired_token","error":{"message":"private details"}}`, "expired_token"},
		{`{"error":{"message":"private details"}}`, ""},
	} {
		result := decode[tokenReply](t, []byte(tc.body))
		if got := result.protocolCode(); got != tc.want {
			t.Errorf("protocol code is %q, want %q", got, tc.want)
		}
	}
}
