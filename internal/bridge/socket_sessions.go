package bridge

import (
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"time"
)

const socketIdleTimeout = time.Hour

type socketSessions struct {
	mu      sync.Mutex
	entries map[string]socketSession
}

type socketSession struct {
	caller   string
	hostID   string
	bound    string
	identity accountIdentity
	expires  time.Time
}

func websocketUpgrade(headers http.Header) bool {
	return strings.EqualFold(headers.Get("Upgrade"), "websocket")
}

// The HTTP upgrade is the only point at which a session can enter the table.
// Once expired, an existing connection must reconnect to acquire a fresh entry.
func (s *socketSessions) open(challenge, caller string, now time.Time) int {
	decoded, err := base64.StdEncoding.Strict().DecodeString(challenge)
	if err != nil || len(decoded) != 16 {
		return http.StatusBadRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]socketSession)
	}
	for key, session := range s.entries {
		if !session.expires.After(now) {
			delete(s.entries, key)
		}
	}
	if _, exists := s.entries[challenge]; exists {
		return http.StatusConflict
	}
	if len(s.entries) >= 4096 {
		return http.StatusServiceUnavailable
	}
	s.entries[challenge] = socketSession{caller: caller, expires: now.Add(socketIdleTimeout)}
	return 0
}

func (s *socketSessions) bind(challenge, caller, hostID string, cred credential, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.entries[challenge]
	if !ok || hostID == "" || session.caller != caller || !session.expires.After(now) {
		return false
	}
	if session.hostID != "" && (session.hostID != hostID || session.bound != cred.BoundIndex || session.identity != cred.Identity) {
		return false
	}
	session.hostID, session.bound, session.identity = hostID, cred.BoundIndex, cred.Identity
	session.expires = now.Add(socketIdleTimeout)
	s.entries[challenge] = session
	return true
}

func (s *socketSessions) known(challenge string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.entries[challenge]
	return ok
}
