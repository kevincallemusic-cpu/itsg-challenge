package auth

import (
	"crypto/rsa"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
)

// RS256 (asymmetric) over HS256: only Go API can sign tokens, Node can only verify.
type Claims struct {
	Username string `json:"username"`
	jwt.RegisteredClaims
}

type Issuer struct {
	privateKey *rsa.PrivateKey
	issuer     string
	audience   string
	ttl        time.Duration
}

type Verifier struct {
	publicKey *rsa.PublicKey
	issuer    string
	audience  string
}

// NewIssuer loads a PEM-encoded RSA private key from disk and returns an Issuer.
func NewIssuer(privateKeyPath, issuer, audience string, ttl time.Duration) (*Issuer, error) {
	pemBytes, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("reading jwt private key at %q: %w", privateKeyPath, err)
	}

	key, err := jwt.ParseRSAPrivateKeyFromPEM(pemBytes)
	if err != nil {
		return nil, fmt.Errorf("parsing jwt private key at %q: %w", privateKeyPath, err)
	}

	// 2048 bits is the current floor for RSA. Refusing to start on a weak key is
	// better than silently issuing tokens that are cheap to forge; a key this
	// short in production is almost always an accident.
	if key.N.BitLen() < 2048 {
		return nil, fmt.Errorf("jwt private key is %d bits; minimum supported is 2048", key.N.BitLen())
	}

	return &Issuer{privateKey: key, issuer: issuer, audience: audience, ttl: ttl}, nil
}

// Issue creates a signed token for the given subject.
func (i *Issuer) Issue(username string) (string, time.Time, error) {
	now := time.Now().UTC()
	expiresAt := now.Add(i.ttl)

	claims := Claims{
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   username,
			Issuer:    i.issuer,
			Audience:  jwt.ClaimStrings{i.audience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			// NotBefore guards against clock skew being exploited to use a token
			// before it was legitimately issued.
			NotBefore: jwt.NewNumericDate(now),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	signed, err := token.SignedString(i.privateKey)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("signing token: %w", err)
	}

	return signed, expiresAt, nil
}

// TTL exposes the configured token lifetime so the login response can report
// expires_in without duplicating the value.
func (i *Issuer) TTL() time.Duration { return i.ttl }

// PublicKey returns the verification key, allowing the Go API to verify the
// tokens it issues without loading a second file.
func (i *Issuer) PublicKey() *rsa.PublicKey { return &i.privateKey.PublicKey }

// NewVerifier builds a Verifier from an already-loaded public key.
func NewVerifier(publicKey *rsa.PublicKey, issuer, audience string) *Verifier {
	return &Verifier{publicKey: publicKey, issuer: issuer, audience: audience}
}

// Verify parses and validates a token string, returning its claims.
//
// The returned errors are always 401-mapped apperr values with deliberately
// coarse messages. Telling an attacker precisely why a forged token failed
// ("bad audience" vs "bad signature") is free reconnaissance; the real reason is
// logged server-side instead.
func (v *Verifier) Verify(tokenString string) (*Claims, error) {
	claims := &Claims{}

	_, err := jwt.ParseWithClaims(tokenString, claims,
		func(token *jwt.Token) (any, error) {
			// CRITICAL: verify the algorithm before trusting the token.
			//
			// This closure is the defence against the classic JWT algorithm
			// confusion attack. Without this check an attacker can change the
			// header to alg:HS256 and sign with our PUBLIC key as the HMAC secret
			// (it is public, so they have it) - and a naive verifier would accept
			// it. Pinning the expected method makes that impossible. The "alg:none"
			// variant is blocked by the same check.
			if token.Method.Alg() != jwt.SigningMethodRS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method %q", token.Method.Alg())
			}
			return v.publicKey, nil
		},
		// Assert issuer and audience. A token that is validly signed but minted
		// for a different system must not be accepted here.
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.audience),
		jwt.WithExpirationRequired(),
		jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
	)
	if err != nil {
		switch {
		case errors.Is(err, jwt.ErrTokenExpired):
			// Expiry is the one distinction worth surfacing: it is not an attack
			// signal, and clients need it to know they should refresh rather than
			// re-prompt for credentials.
			return nil, apperr.Unauthorized("token has expired").WithCause(err)
		default:
			return nil, apperr.Unauthorized("invalid token").WithCause(err)
		}
	}

	return claims, nil
}
