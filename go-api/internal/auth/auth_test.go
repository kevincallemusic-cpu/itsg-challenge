package auth

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
)

const (
	testIssuer   = "itsg-go-api"
	testAudience = "itsg-clients"
)

// writeTestKey generates a key pair and writes the private half to a temp file,
// returning its path. t.TempDir() is cleaned up automatically.
func writeTestKey(t *testing.T, bits int) (string, *rsa.PrivateKey) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatalf("generating test key: %v", err)
	}

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshalling test key: %v", err)
	}

	path := filepath.Join(t.TempDir(), "jwt_private.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatalf("writing test key: %v", err)
	}

	return path, key
}

func newTestIssuer(t *testing.T, ttl time.Duration) *Issuer {
	t.Helper()
	path, _ := writeTestKey(t, 2048)
	issuer, err := NewIssuer(path, testIssuer, testAudience, ttl)
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}
	return issuer
}

func TestIssueAndVerify_RoundTrip(t *testing.T) {
	issuer := newTestIssuer(t, 15*time.Minute)
	verifier := NewVerifier(issuer.PublicKey(), testIssuer, testAudience)

	token, expiresAt, err := issuer.Issue("demo")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if token == "" {
		t.Fatal("Issue returned an empty token")
	}
	if !expiresAt.After(time.Now()) {
		t.Errorf("expiresAt %v is not in the future", expiresAt)
	}

	claims, err := verifier.Verify(token)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.Username != "demo" {
		t.Errorf("Username = %q, want %q", claims.Username, "demo")
	}
	if claims.Subject != "demo" {
		t.Errorf("Subject = %q, want %q", claims.Subject, "demo")
	}
	if claims.Issuer != testIssuer {
		t.Errorf("Issuer = %q, want %q", claims.Issuer, testIssuer)
	}
}

// TestVerify_RejectsAlgorithmConfusion is the most important security test here.
//
// The attack: an attacker takes our PUBLIC key (which is public by design), and
// forges a token signed with HS256 using that public key's bytes as the HMAC
// secret. A verifier that trusts the token header's `alg` field would look up
// "the key" and validate it successfully - granting the attacker arbitrary claims.
//
// Our verifier must reject this. If this test ever fails, authentication is
// completely broken.
func TestVerify_RejectsAlgorithmConfusion(t *testing.T) {
	issuer := newTestIssuer(t, 15*time.Minute)
	publicKey := issuer.PublicKey()
	verifier := NewVerifier(publicKey, testIssuer, testAudience)

	// Serialise the public key exactly as an attacker who fetched it would.
	publicDER, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatalf("marshalling public key: %v", err)
	}
	publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})

	now := time.Now()
	forged := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		Username: "attacker",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "attacker",
			Issuer:    testIssuer,
			Audience:  jwt.ClaimStrings{testAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
		},
	})

	forgedString, err := forged.SignedString(publicPEM)
	if err != nil {
		t.Fatalf("signing forged token: %v", err)
	}

	if _, err := verifier.Verify(forgedString); err == nil {
		t.Fatal("SECURITY FAILURE: verifier accepted an HS256 token signed with the public key " +
			"(algorithm confusion attack). The signing method must be pinned to RS256.")
	}
}

// TestVerify_RejectsUnsignedToken covers the `alg: none` variant of the same
// class of attack.
func TestVerify_RejectsUnsignedToken(t *testing.T) {
	issuer := newTestIssuer(t, 15*time.Minute)
	verifier := NewVerifier(issuer.PublicKey(), testIssuer, testAudience)

	unsigned := jwt.NewWithClaims(jwt.SigningMethodNone, Claims{
		Username: "attacker",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "attacker",
			Issuer:    testIssuer,
			Audience:  jwt.ClaimStrings{testAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})

	tokenString, err := unsigned.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("creating unsigned token: %v", err)
	}

	if _, err := verifier.Verify(tokenString); err == nil {
		t.Fatal("SECURITY FAILURE: verifier accepted an unsigned (alg:none) token")
	}
}

func TestVerify_Rejects(t *testing.T) {
	issuer := newTestIssuer(t, 15*time.Minute)

	t.Run("expired token", func(t *testing.T) {
		// A negative TTL produces an already-expired token without a sleep, keeping
		// the test instant and deterministic.
		expiredIssuer := newTestIssuer(t, -1*time.Minute)
		verifier := NewVerifier(expiredIssuer.PublicKey(), testIssuer, testAudience)

		token, _, err := expiredIssuer.Issue("demo")
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}

		_, err = verifier.Verify(token)
		if err == nil {
			t.Fatal("expected an error for an expired token")
		}

		var appErr *apperr.Error
		if !errors.As(err, &appErr) {
			t.Fatalf("expected *apperr.Error, got %T", err)
		}
		if appErr.Code != apperr.CodeUnauthorized {
			t.Errorf("Code = %q, want %q", appErr.Code, apperr.CodeUnauthorized)
		}
		// Expiry is the one failure we surface specifically, so clients know to refresh.
		if !strings.Contains(appErr.Message, "expired") {
			t.Errorf("Message = %q, expected it to mention expiry", appErr.Message)
		}
	})

	t.Run("token signed by a different key", func(t *testing.T) {
		otherIssuer := newTestIssuer(t, 15*time.Minute)
		token, _, err := otherIssuer.Issue("demo")
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}

		verifier := NewVerifier(issuer.PublicKey(), testIssuer, testAudience)
		if _, err := verifier.Verify(token); err == nil {
			t.Fatal("expected an error for a token signed by an unknown key")
		}
	})

	t.Run("wrong issuer", func(t *testing.T) {
		verifier := NewVerifier(issuer.PublicKey(), "some-other-issuer", testAudience)
		token, _, _ := issuer.Issue("demo")
		if _, err := verifier.Verify(token); err == nil {
			t.Fatal("expected an error when the issuer claim does not match")
		}
	})

	t.Run("wrong audience", func(t *testing.T) {
		verifier := NewVerifier(issuer.PublicKey(), testIssuer, "some-other-audience")
		token, _, _ := issuer.Issue("demo")
		if _, err := verifier.Verify(token); err == nil {
			t.Fatal("expected an error when the audience claim does not match")
		}
	})

	t.Run("malformed tokens", func(t *testing.T) {
		verifier := NewVerifier(issuer.PublicKey(), testIssuer, testAudience)
		for _, tokenString := range []string{
			"",
			"not-a-jwt",
			"a.b.c",
			"Bearer something",
		} {
			if _, err := verifier.Verify(tokenString); err == nil {
				t.Errorf("expected an error for malformed token %q", tokenString)
			}
		}
	})
}

// TestNewIssuer_RejectsWeakKey verifies we refuse to start with an RSA key below
// the 2048-bit floor rather than silently issuing forgeable tokens.
func TestNewIssuer_RejectsWeakKey(t *testing.T) {
	path, _ := writeTestKey(t, 1024)

	_, err := NewIssuer(path, testIssuer, testAudience, time.Minute)
	if err == nil {
		t.Fatal("expected NewIssuer to reject a 1024-bit key")
	}
	if !strings.Contains(err.Error(), "2048") {
		t.Errorf("error should mention the 2048-bit minimum, got: %v", err)
	}
}

func TestNewIssuer_MissingOrInvalidKeyFile(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		if _, err := NewIssuer(filepath.Join(t.TempDir(), "nope.pem"), testIssuer, testAudience, time.Minute); err == nil {
			t.Fatal("expected an error for a missing key file")
		}
	})

	t.Run("not a PEM key", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "garbage.pem")
		if err := os.WriteFile(path, []byte("this is not a key"), 0o600); err != nil {
			t.Fatalf("writing fixture: %v", err)
		}
		if _, err := NewIssuer(path, testIssuer, testAudience, time.Minute); err == nil {
			t.Fatal("expected an error for a malformed key file")
		}
	})
}

// --- Credential store --------------------------------------------------------

const (
	testUsername = "demo"
	testPassword = "demo1234"
)

func newTestCredentialStore(t *testing.T) *DemoCredentialStore {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hashing test password: %v", err)
	}
	return NewDemoCredentialStore(testUsername, string(hash))
}

func TestDemoCredentialStore_Verify(t *testing.T) {
	store := newTestCredentialStore(t)

	t.Run("accepts valid credentials", func(t *testing.T) {
		if err := store.Verify(testUsername, testPassword); err != nil {
			t.Errorf("expected valid credentials to be accepted, got %v", err)
		}
	})

	testCases := []struct {
		name     string
		username string
		password string
	}{
		{"wrong password", testUsername, "wrong-password"},
		{"wrong username", "attacker", testPassword},
		{"both wrong", "attacker", "wrong-password"},
		{"empty password", testUsername, ""},
		{"empty username", "", testPassword},
		{"both empty", "", ""},
		{"username case mismatch", "DEMO", testPassword},
		{"password case mismatch", testUsername, "DEMO1234"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := store.Verify(tc.username, tc.password)
			if err == nil {
				t.Fatalf("expected credentials (%q, %q) to be rejected", tc.username, tc.password)
			}

			var appErr *apperr.Error
			if !errors.As(err, &appErr) {
				t.Fatalf("expected *apperr.Error, got %T", err)
			}
			if appErr.Code != apperr.CodeUnauthorized {
				t.Errorf("Code = %q, want %q", appErr.Code, apperr.CodeUnauthorized)
			}
		})
	}
}

// TestDemoCredentialStore_DoesNotLeakWhichFieldWasWrong guards against user
// enumeration. A different message for "no such user" versus "wrong password"
// lets an attacker discover valid usernames for free.
func TestDemoCredentialStore_DoesNotLeakWhichFieldWasWrong(t *testing.T) {
	store := newTestCredentialStore(t)

	wrongUser := store.Verify("attacker", testPassword)
	wrongPass := store.Verify(testUsername, "wrong-password")

	if wrongUser == nil || wrongPass == nil {
		t.Fatal("expected both attempts to fail")
	}
	if wrongUser.Error() != wrongPass.Error() {
		t.Errorf("error messages differ, leaking which field was wrong:\n  wrong username: %q\n  wrong password: %q",
			wrongUser.Error(), wrongPass.Error())
	}
}

// TestEnvExampleHashMatchesDocumentedPassword keeps documentation honest.
//
// .env.example claims its DEMO_PASSWORD_HASH corresponds to "demo1234". If
// someone rotates the hash and forgets to update the comment, every new developer
// hits a login failure they cannot diagnose. This test makes that drift a build
// failure instead of a support request.
func TestEnvExampleHashMatchesDocumentedPassword(t *testing.T) {
	const documentedPassword = "demo1234"

	file, err := os.Open(filepath.Join("..", "..", "..", ".env.example"))
	if err != nil {
		t.Fatalf("opening .env.example: %v", err)
	}
	defer file.Close()

	var hash string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if after, ok := strings.CutPrefix(line, "DEMO_PASSWORD_HASH="); ok {
			hash = after
			break
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("reading .env.example: %v", err)
	}
	if hash == "" {
		t.Fatal("DEMO_PASSWORD_HASH not found in .env.example")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(documentedPassword)); err != nil {
		t.Errorf("the DEMO_PASSWORD_HASH in .env.example does not match the documented "+
			"password %q; regenerate it with: go run ./cmd/genkeys -password %q",
			documentedPassword, documentedPassword)
	}
}
