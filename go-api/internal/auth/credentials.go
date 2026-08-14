package auth

import (
	"crypto/subtle"

	"golang.org/x/crypto/bcrypt"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
)

type CredentialStore interface {
	// Returns nil when valid, or a 401 apperr.
	Verify(username, password string) error
}

// Single hard-coded user with bcrypt-hashed password from config.
type DemoCredentialStore struct {
	username     string
	passwordHash []byte
}

func NewDemoCredentialStore(username, passwordHash string) *DemoCredentialStore {
	return &DemoCredentialStore{
		username:     username,
		passwordHash: []byte(passwordHash),
	}
}

// Constant-time username cmp + always runs bcrypt to prevent enumeration oracle.
func (s *DemoCredentialStore) Verify(username, password string) error {
	usernameMatches := subtle.ConstantTimeCompare([]byte(username), []byte(s.username)) == 1

	// Run unconditionally so both branches cost the same.
	passwordErr := bcrypt.CompareHashAndPassword(s.passwordHash, []byte(password))

	if !usernameMatches || passwordErr != nil {
		// One message for both failure modes: never reveal WHICH half was wrong.
		return apperr.Unauthorized("invalid username or password")
	}

	return nil
}
