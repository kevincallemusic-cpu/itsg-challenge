import express, { type Express } from "express";
import jwt from "jsonwebtoken";
import request from "supertest";
import { beforeAll, describe, expect, it } from "vitest";

import { buildErrorHandler } from "./error-handler.js";
import { authenticate } from "./authenticate.js";
import { requestId } from "./request-id.js";
import {
  generateTestKeyPair,
  signTestToken,
  TEST_AUDIENCE,
  TEST_ISSUER,
  TEST_USERNAME,
  type TestKeyPair,
} from "../test-support/keys.js";

/** A logger stub. The middleware must not depend on a real pino instance. */
const silentLogger = {
  error: () => {},
  warn: () => {},
};

let keys: TestKeyPair;
let app: Express;

beforeAll(() => {
  keys = generateTestKeyPair();

  app = express();
  app.use(requestId);
  app.use(
    authenticate({
      publicKey: keys.publicKey,
      issuer: TEST_ISSUER,
      audience: TEST_AUDIENCE,
    }),
  );
  app.get("/protected", (req, res) => {
    res.status(200).json({ username: (req as { username?: string }).username });
  });
  app.use(buildErrorHandler(silentLogger));
});

describe("authenticate", () => {
  it("accepts a valid RS256 token and exposes the identity", async () => {
    const token = signTestToken({ privateKey: keys.privateKey });

    const response = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${token}`);

    expect(response.status).toBe(200);
    expect(response.body.username).toBe(TEST_USERNAME);
  });

  it("accepts the Bearer scheme case-insensitively", async () => {
    // RFC 7235 defines auth scheme names as case-insensitive. Rejecting "bearer"
    // would violate the spec and break legitimate clients for no security benefit.
    const token = signTestToken({ privateKey: keys.privateKey });

    for (const scheme of ["Bearer", "bearer", "BEARER", "BeArEr"]) {
      const response = await request(app)
        .get("/protected")
        .set("Authorization", `${scheme} ${token}`);

      expect(response.status, `scheme "${scheme}" must be accepted`).toBe(200);
    }
  });

  /**
   * THE MOST IMPORTANT SECURITY TEST IN THIS SERVICE.
   *
   * The attack: our public key is, by design, public. An attacker takes it, changes
   * the token header to alg:HS256, and signs a forged payload using the public key's
   * BYTES as the HMAC secret. A verifier that trusts the header's `alg` field will
   * look up "the key" and validate the signature successfully - granting the attacker
   * any claims they like.
   *
   * Pinning `algorithms: ["RS256"]` is what prevents this. If this test ever fails,
   * authentication is completely broken and anyone can impersonate any user.
   */
  it("rejects an HS256 token signed with the public key (algorithm confusion)", async () => {
    const forged = jwt.sign({ username: "attacker" }, keys.publicKey, {
      algorithm: "HS256",
      subject: "attacker",
      issuer: TEST_ISSUER,
      audience: TEST_AUDIENCE,
      expiresIn: "15m",
    });

    const response = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${forged}`);

    expect(
      response.status,
      "SECURITY FAILURE: an HS256 token signed with the public key was accepted. " +
        "The verifier must pin algorithms to RS256.",
    ).toBe(401);
  });

  it("rejects an unsigned (alg:none) token", async () => {
    // The other variant of the same attack class.
    const header = Buffer.from(JSON.stringify({ alg: "none", typ: "JWT" })).toString(
      "base64url",
    );
    const payload = Buffer.from(
      JSON.stringify({
        username: "attacker",
        sub: "attacker",
        iss: TEST_ISSUER,
        aud: TEST_AUDIENCE,
        exp: Math.floor(Date.now() / 1000) + 3600,
      }),
    ).toString("base64url");
    const unsigned = `${header}.${payload}.`;

    const response = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${unsigned}`);

    expect(
      response.status,
      "SECURITY FAILURE: an unsigned alg:none token was accepted",
    ).toBe(401);
  });

  it("rejects a token signed by a different key pair", async () => {
    const attackerKeys = generateTestKeyPair();
    const token = signTestToken({ privateKey: attackerKeys.privateKey });

    const response = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${token}`);

    expect(response.status).toBe(401);
  });

  it("rejects a token from an unexpected issuer or audience", async () => {
    // A validly signed token minted for a DIFFERENT system must not be honoured here.
    // Verifying the signature alone is not sufficient.
    const wrongIssuer = signTestToken({
      privateKey: keys.privateKey,
      issuer: "some-other-service",
    });
    const wrongAudience = signTestToken({
      privateKey: keys.privateKey,
      audience: "some-other-audience",
    });

    for (const [label, token] of [
      ["issuer", wrongIssuer],
      ["audience", wrongAudience],
    ] as const) {
      const response = await request(app)
        .get("/protected")
        .set("Authorization", `Bearer ${token}`);

      expect(response.status, `a token with a wrong ${label} must be rejected`).toBe(401);
    }
  });

  it("rejects an expired token and says so", async () => {
    const expired = signTestToken({
      privateKey: keys.privateKey,
      expiresIn: "-1m", // already expired, no need to wait
    });

    const response = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${expired}`);

    expect(response.status).toBe(401);
    // Expiry is the ONE reason worth surfacing: it is not an attack signal, and a
    // client needs it to know it should refresh rather than re-prompt for credentials.
    expect(response.body.error.message).toContain("expired");
  });

  it("rejects malformed or missing credentials", async () => {
    const cases: { name: string; header?: string }[] = [
      { name: "no header" },
      { name: "empty header", header: "" },
      { name: "scheme only", header: "Bearer" },
      { name: "empty token", header: "Bearer " },
      { name: "wrong scheme", header: "Basic dXNlcjpwYXNz" },
      { name: "no scheme", header: "just-a-token" },
      { name: "garbage token", header: "Bearer not-a-jwt" },
      { name: "two segments", header: "Bearer aaa.bbb" },
    ];

    for (const { name, header } of cases) {
      const req = request(app).get("/protected");
      if (header !== undefined) {
        void req.set("Authorization", header);
      }
      const response = await req;

      expect(response.status, `"${name}" must be rejected`).toBe(401);
      expect(response.body.error.code, `"${name}" error code`).toBe("UNAUTHORIZED");
    }
  });

  it("advertises the Bearer scheme on a 401", async () => {
    // RFC 7235: a 401 must tell the client which scheme to use, so it knows how to
    // retry rather than having to guess.
    const response = await request(app).get("/protected");

    expect(response.status).toBe(401);
    expect(response.headers["www-authenticate"]).toContain("Bearer");
  });

  it("does not reveal why verification failed", async () => {
    // Distinguishing "bad signature" from "wrong audience" gives an attacker a
    // feedback loop for tuning forged tokens. All non-expiry failures must look alike.
    const attackerKeys = generateTestKeyPair();

    const badSignature = signTestToken({ privateKey: attackerKeys.privateKey });
    const wrongAudience = signTestToken({
      privateKey: keys.privateKey,
      audience: "other",
    });

    const first = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${badSignature}`);
    const second = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${wrongAudience}`);

    expect(first.body.error.message).toBe(second.body.error.message);
  });

  it("rejects a token whose subject is missing", async () => {
    const noSubject = jwt.sign({}, keys.privateKey, {
      algorithm: "RS256",
      issuer: TEST_ISSUER,
      audience: TEST_AUDIENCE,
      expiresIn: "15m",
    });

    const response = await request(app)
      .get("/protected")
      .set("Authorization", `Bearer ${noSubject}`);

    expect(response.status).toBe(401);
  });
});
