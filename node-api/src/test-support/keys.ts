/**
 * Test-only helpers for generating RSA key pairs and tokens.
 *
 * Keys are generated in-process rather than committed as fixtures. Committing a
 * private key - even a test one - trains everyone reading the repository that key
 * material in git is acceptable, and creates a fixture that eventually gets copied
 * into something real.
 */

import { generateKeyPairSync } from "node:crypto";
import jwt from "jsonwebtoken";

export const TEST_ISSUER = "itsg-go-api";
export const TEST_AUDIENCE = "itsg-clients";
export const TEST_USERNAME = "demo";

export interface TestKeyPair {
  privateKey: string;
  publicKey: string;
}

/**
 * Generates a 2048-bit RSA key pair in PEM format.
 *
 * PKCS#8 (private) and SPKI (public) are the encodings produced by the Go service's
 * genkeys command, so these tests exercise the same formats the real system uses.
 */
export function generateTestKeyPair(): TestKeyPair {
  const { privateKey, publicKey } = generateKeyPairSync("rsa", {
    modulusLength: 2048,
    privateKeyEncoding: { type: "pkcs8", format: "pem" },
    publicKeyEncoding: { type: "spki", format: "pem" },
  });

  return { privateKey, publicKey };
}

interface TokenOptions {
  privateKey: string;
  username?: string;
  issuer?: string;
  audience?: string;
  /**
   * Typed from jsonwebtoken's own SignOptions rather than as `string | number`.
   *
   * A hand-widened type would force a cast at the call site, and under
   * exactOptionalPropertyTypes that cast can smuggle `undefined` into a property the
   * library declares as required-when-present. Deriving the type keeps the compiler
   * able to verify it - the fix is to type the input correctly, not to cast the output.
   */
  expiresIn?: NonNullable<jwt.SignOptions["expiresIn"]>;
}

/** Signs a valid RS256 token, mimicking what the Go API issues. */
export function signTestToken({
  privateKey,
  username = TEST_USERNAME,
  issuer = TEST_ISSUER,
  audience = TEST_AUDIENCE,
  expiresIn = "15m",
}: TokenOptions): string {
  // The options are built as an explicitly typed object rather than inlined. Inlining
  // them breaks jsonwebtoken's overload resolution: TypeScript matches the
  // (payload, key, callback) overload instead and reports that `algorithm` is not a
  // property of SignCallback - an error that points nowhere near the real cause.
  // Naming the type makes the intended overload unambiguous.
  const options: jwt.SignOptions = {
    algorithm: "RS256",
    subject: username,
    issuer,
    audience,
    expiresIn,
  };

  return jwt.sign({ username }, privateKey, options);
}
