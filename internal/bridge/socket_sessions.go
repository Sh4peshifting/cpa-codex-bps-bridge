package bridge

import (
	"crypto/sha256"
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
	caller  string
	hostID  string
	expires time.Time
	opaque  map[[sha256.Size]byte]socketOwner
}

type socketOwner struct {
	bound    string
	identity accountIdentity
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

type socketTurn int

const (
	socketInvalid socketTurn = iota
	socketAccepted
	socketOpaqueHistory
)

func (s *socketSessions) bind(challenge, caller, hostID string, cred credential, opaque [][sha256.Size]byte, now time.Time) socketTurn {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.entries[challenge]
	if !ok || hostID == "" || session.caller != caller || !session.expires.After(now) ||
		(session.hostID != "" && session.hostID != hostID) {
		return socketInvalid
	}
	owner := socketOwner{cred.BoundIndex, cred.Identity}
	for _, digest := range opaque {
		if session.opaque[digest] != owner {
			return socketOpaqueHistory
		}
	}
	session.hostID = hostID
	session.expires = now.Add(socketIdleTimeout)
	s.entries[challenge] = session
	return socketAccepted
}

func (s *socketSessions) remember(challenge, hostID string, owner socketOwner, digest [sha256.Size]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.entries[challenge]
	if !ok || session.hostID != hostID {
		return
	}
	if session.opaque == nil {
		session.opaque = make(map[[sha256.Size]byte]socketOwner)
	}
	if len(session.opaque) < 256 {
		if previous, exists := session.opaque[digest]; !exists || previous == owner {
			session.opaque[digest] = owner
		} else {
			// A repeated opaque payload shared across identities has ambiguous provenance.
			session.opaque[digest] = socketOwner{}
		}
	}
	s.entries[challenge] = session
}

func (s *socketSessions) known(challenge string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.entries[challenge]
	return ok
}
