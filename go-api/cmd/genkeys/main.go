// Command genkeys is a developer utility that generates the RS256 key pair used
// for JWT signing, and optionally bcrypt-hashes a password.
//
// Why ship this instead of documenting `openssl genrsa` in the README?
//
// openssl is not reliably present on Windows, and the exact incantation for
// PKCS#8 output differs between openssl 1.x and 3.x. A committed Go program is
// cross-platform, version-stable, and self-documenting: it turns "follow these
// five shell commands and hope" into one reproducible command. Lowering the
// friction of a correct security setup makes the insecure shortcut less tempting.
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/crypto/bcrypt"
)

const (
	// 2048 bits is the practical floor for RSA today and is what auth.NewIssuer
	// enforces at startup.
	keySize = 2048

	privateKeyFileName = "jwt_private.pem"
	publicKeyFileName  = "jwt_public.pem"
)

func main() {
	outDir := flag.String("out", "./keys", "directory in which to write the key pair")
	password := flag.String("password", "", "if set, print a bcrypt hash of this password instead of generating keys")
	force := flag.Bool("force", false, "overwrite existing key files")
	flag.Parse()

	if *password != "" {
		if err := printPasswordHash(*password); err != nil {
			fail(err)
		}
		return
	}

	if err := generateKeyPair(*outDir, *force); err != nil {
		fail(err)
	}
}

func printPasswordHash(password string) error {
	// bcrypt.DefaultCost (10) is a deliberate balance: high enough to make
	// offline brute force expensive, low enough that a login request stays
	// responsive. It is also a tunable defence - the cost can be raised as
	// hardware improves without changing any code.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hashing password: %w", err)
	}

	fmt.Println("Add this to your .env file:")
	fmt.Printf("DEMO_PASSWORD_HASH=%s\n", hash)
	return nil
}

func generateKeyPair(outDir string, force bool) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("creating output directory %q: %w", outDir, err)
	}

	privatePath := filepath.Join(outDir, privateKeyFileName)
	publicPath := filepath.Join(outDir, publicKeyFileName)

	// Refuse to clobber existing keys unless explicitly forced. Silently rotating
	// a signing key invalidates every issued token; that should be a conscious act.
	if !force {
		for _, path := range []string{privatePath, publicPath} {
			if _, err := os.Stat(path); err == nil {
				return fmt.Errorf("%s already exists; pass -force to overwrite "+
					"(this invalidates all previously issued tokens)", path)
			}
		}
	}

	key, err := rsa.GenerateKey(rand.Reader, keySize)
	if err != nil {
		return fmt.Errorf("generating rsa key: %w", err)
	}

	// PKCS#8 for the private key and PKIX for the public key are the modern,
	// widely interoperable encodings, understood by Go, Node's crypto module and
	// virtually every JWT library.
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fmt.Errorf("marshalling private key: %w", err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return fmt.Errorf("marshalling public key: %w", err)
	}

	// 0o600 on the private key: readable only by its owner. A world-readable
	// signing key on a shared host is equivalent to having no authentication.
	if err := writePEM(privatePath, "PRIVATE KEY", privateDER, 0o600); err != nil {
		return err
	}
	// The public key is meant to be distributed, so 0o644 is correct.
	if err := writePEM(publicPath, "PUBLIC KEY", publicDER, 0o644); err != nil {
		return err
	}

	fmt.Printf("Generated %d-bit RSA key pair:\n", keySize)
	fmt.Printf("  private (go-api signs with this):    %s\n", privatePath)
	fmt.Printf("  public  (node-api verifies with it): %s\n", publicPath)
	fmt.Println("\nThe private key must never be committed. The keys/ directory is git-ignored.")
	return nil
}

func writePEM(path, blockType string, der []byte, perm os.FileMode) error {
	// Create the file with restrictive permissions from the outset rather than
	// chmod-ing afterwards: the latter leaves a window where the key is exposed.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("creating %q: %w", path, err)
	}
	defer file.Close()

	if err := pem.Encode(file, &pem.Block{Type: blockType, Bytes: der}); err != nil {
		return fmt.Errorf("encoding %q: %w", path, err)
	}
	return nil
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "genkeys: %v\n", err)
	os.Exit(1)
}
