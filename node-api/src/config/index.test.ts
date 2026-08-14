import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { generateKeyPairSync } from "node:crypto";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { loadConfig } from "./index.js";

/**
 * Config tests mutate process.env, so they cannot run in parallel with each other.
 * Vitest isolates test FILES by default, and the explicit save/restore below keeps
 * each test in this file independent.
 */
let savedEnv: NodeJS.ProcessEnv;
let tempDir: string;
let publicKeyPath: string;
let privateKeyPath: string;

beforeEach(() => {
  savedEnv = { ...process.env };

  tempDir = mkdtempSync(join(tmpdir(), "itsg-config-test-"));

  const { privateKey, publicKey } = generateKeyPairSync("rsa", {
    modulusLength: 2048,
    privateKeyEncoding: { type: "pkcs8", format: "pem" },
    publicKeyEncoding: { type: "spki", format: "pem" },
  });

  publicKeyPath = join(tempDir, "jwt_public.pem");
  privateKeyPath = join(tempDir, "jwt_private.pem");
  writeFileSync(publicKeyPath, publicKey);
  writeFileSync(privateKeyPath, privateKey);

  // Clear anything inherited from the developer's shell so tests are deterministic.
  for (const key of [
    "APP_ENV",
    "LOG_LEVEL",
    "NODE_API_PORT",
    "MAX_MATRIX_DIMENSION",
    "JWT_ISSUER",
    "JWT_AUDIENCE",
  ]) {
    delete process.env[key];
  }

  process.env.JWT_PUBLIC_KEY_PATH = publicKeyPath;
});

afterEach(() => {
  process.env = savedEnv;
});

describe("loadConfig", () => {
  it("applies sensible defaults", () => {
    const config = loadConfig();

    expect(config.port).toBe(3000);
    expect(config.env).toBe("development");
    expect(config.isDevelopment).toBe(true);
    expect(config.maxMatrixDimension).toBe(100);
    expect(config.jwtIssuer).toBe("itsg-go-api");
    expect(config.jwtAudience).toBe("itsg-clients");
    expect(config.jwtPublicKey).toContain("BEGIN PUBLIC KEY");
  });

  it("reads overrides from the environment", () => {
    process.env.APP_ENV = "production";
    process.env.NODE_API_PORT = "4000";
    process.env.MAX_MATRIX_DIMENSION = "25";
    process.env.JWT_ISSUER = "custom-issuer";

    const config = loadConfig();

    expect(config.port).toBe(4000);
    expect(config.env).toBe("production");
    expect(config.isDevelopment).toBe(false);
    expect(config.maxMatrixDimension).toBe(25);
    expect(config.jwtIssuer).toBe("custom-issuer");
  });

  it("returns a frozen object", () => {
    // Shared mutable configuration produces bugs that are near-impossible to trace
    // back to whichever module mutated it.
    const config = loadConfig();

    expect(Object.isFrozen(config)).toBe(true);
  });

  /**
   * THE MOST IMPORTANT CONFIG TEST.
   *
   * Mounting the PRIVATE key here would "work" - jsonwebtoken can verify with a
   * private key - which is exactly why it must be rejected. This service must be
   * structurally incapable of signing tokens; if it holds the private key, the entire
   * rationale for RS256 over a shared secret evaporates.
   */
  it("refuses to start if given the private key", () => {
    process.env.JWT_PUBLIC_KEY_PATH = privateKeyPath;

    expect(() => loadConfig()).toThrow(/PRIVATE key/i);
  });

  it("fails fast when the key file is missing", () => {
    process.env.JWT_PUBLIC_KEY_PATH = join(tempDir, "does-not-exist.pem");

    // Crashing at boot is far easier to diagnose than a 401 on every request later.
    expect(() => loadConfig()).toThrow(/could not read the public key/i);
  });

  it("rejects a file that is not a PEM public key", () => {
    const garbagePath = join(tempDir, "garbage.pem");
    writeFileSync(garbagePath, "this is not a key");
    process.env.JWT_PUBLIC_KEY_PATH = garbagePath;

    expect(() => loadConfig()).toThrow(/PEM-encoded public key/i);
  });

  it("rejects invalid numeric values", () => {
    const cases: { key: string; value: string }[] = [
      { key: "NODE_API_PORT", value: "not-a-number" },
      { key: "NODE_API_PORT", value: "70000" },
      { key: "NODE_API_PORT", value: "0" },
      { key: "NODE_API_PORT", value: "3.5" },
      { key: "MAX_MATRIX_DIMENSION", value: "0" },
      { key: "MAX_MATRIX_DIMENSION", value: "-5" },
    ];

    for (const { key, value } of cases) {
      process.env[key] = value;
      expect(() => loadConfig(), `${key}=${value}`).toThrow();
      delete process.env[key];
    }
  });

  it("reports every problem at once", () => {
    // Someone bootstrapping the service should learn about all their mistakes in one
    // run, not across three restarts.
    process.env.NODE_API_PORT = "-1";
    process.env.MAX_MATRIX_DIMENSION = "-5";
    process.env.JWT_PUBLIC_KEY_PATH = join(tempDir, "missing.pem");

    let message = "";
    try {
      loadConfig();
    } catch (error) {
      message = error instanceof Error ? error.message : String(error);
    }

    expect(message).toContain("NODE_API_PORT");
    expect(message).toContain("MAX_MATRIX_DIMENSION");
    expect(message).toContain("JWT_PUBLIC_KEY_PATH");
  });
});
