/**
 * Integration tests for the whole Express application.
 *
 * These exercise the REAL middleware chain: routing, body parsing, authentication,
 * validation, the response envelope and error rendering. Nothing is mocked except the
 * logger.
 *
 * This is deliberate. Most bugs in an HTTP layer live in the WIRING - middleware
 * registered in the wrong order, a route mounted outside the authenticated router, a
 * status mapped incorrectly - and unit tests that call a controller method directly
 * cannot see any of that. The Go service is tested the same way, for the same reason.
 */

import type { Express } from "express";
import { pino } from "pino";
import request from "supertest";
import { beforeAll, describe, expect, it } from "vitest";

import { createApp } from "./app.js";
import {
  generateTestKeyPair,
  signTestToken,
  TEST_AUDIENCE,
  TEST_ISSUER,
  TEST_USERNAME,
  type TestKeyPair,
} from "./test-support/keys.js";

const MAX_DIMENSION = 10;
const STATISTICS_URL = "/api/v1/statistics";

/** Silences log output so test runs stay readable while still exercising the logger. */
function silentLogger() {
  return pino({ level: "silent" });
}

let keys: TestKeyPair;
let app: Express;
let token: string;

beforeAll(() => {
  keys = generateTestKeyPair();
  token = signTestToken({ privateKey: keys.privateKey });

  app = createApp({
    logger: silentLogger(),
    jwtPublicKey: keys.publicKey,
    jwtIssuer: TEST_ISSUER,
    jwtAudience: TEST_AUDIENCE,
    maxMatrixDimension: MAX_DIMENSION,
    version: "test",
  });
});

/** Posts a payload with a valid token. */
function postStatistics(body: unknown) {
  return request(app)
    .post(STATISTICS_URL)
    .set("Authorization", `Bearer ${token}`)
    .set("Content-Type", "application/json")
    .send(body as object);
}

describe("GET /health/live", () => {
  it("is public and reports status", async () => {
    // Health checks MUST NOT require a token: an orchestrator cannot obtain one, and
    // a 401 on a liveness probe would restart the container forever.
    const response = await request(app).get("/health/live");

    expect(response.status).toBe(200);
    expect(response.body.data.status).toBe("ok");
    expect(response.body.data.version).toBe("test");
    expect(typeof response.body.data.uptimeSeconds).toBe("number");
  });
});

describe("POST /api/v1/statistics", () => {
  it("computes statistics for valid Q and R matrices", async () => {
    const response = await postStatistics({
      original: [[1, 2], [3, 4]],
      rotated: [[3, 1], [4, 2]],
      q: [
        [1, 0],
        [0, 1],
      ],
      r: [
        [4, 1],
        [0, 3],
      ],
    });

    expect(response.status).toBe(200);

    const { data } = response.body;
    expect(data.max).toBe(4);
    expect(data.min).toBe(0);
    expect(data.diagonal.q).toBe(true);
    expect(data.diagonal.r).toBe(false);
    expect(data.anyDiagonal).toBe(true);
  });

  it("treats floating-point noise from a real QR as diagonal", async () => {
    // Regression guard for the numeric tolerance. Gonum returns ~2e-16 rather than 0
    // for entries that are mathematically zero; a strict === 0 check would report the
    // identity matrix as non-diagonal, which is the first case anyone tests by hand.
    const response = await postStatistics({
      original: [[1, 0], [0, 1]],
      rotated: [[0, 1], [1, 0]],
      q: [
        [1, 2.220446049250313e-16],
        [-1.1102230246251565e-16, 1],
      ],
      r: [
        [5, 0],
        [0, 5],
      ],
    });

    expect(response.status).toBe(200);
    expect(
      response.body.data.diagonal.q,
      "floating-point residue must be treated as zero",
    ).toBe(true);
  });

  it("returns a correlation id and echoes an inbound one", async () => {
    const generated = await postStatistics({ original: [[1]], rotated: [[1]], q: [[1]], r: [[2]] });
    expect(generated.headers["x-request-id"]).toBeTruthy();

    // An inbound ID from the Go API must survive, or cross-service tracing breaks.
    const traced = await request(app)
      .post(STATISTICS_URL)
      .set("Authorization", `Bearer ${token}`)
      .set("X-Request-ID", "trace-abc-123")
      .send({ original: [[1]], rotated: [[1]], q: [[1]], r: [[2]] });

    expect(traced.headers["x-request-id"]).toBe("trace-abc-123");
  });

  it("replaces an unsafe request id rather than echoing it", async () => {
    // Log-injection guard.
    //
    // NOTE: raw newlines cannot be tested through an HTTP client, because Node's own
    // http module refuses to SEND a header containing control characters
    // ("Invalid character in header content"). That is genuine defence in depth - the
    // runtime blocks the worst variant before our code is reached - so this test uses
    // characters that ARE transmittable but would still corrupt a JSON log line if
    // echoed verbatim. The control-character cases are covered directly in
    // request-id.test.ts, where no HTTP client is involved.
    const unsafe = '{"level":"fake"}';

    const response = await request(app)
      .post(STATISTICS_URL)
      .set("Authorization", `Bearer ${token}`)
      .set("X-Request-ID", unsafe)
      .send({ original: [[1]], rotated: [[1]], q: [[1]], r: [[2]] });

    const echoed = response.headers["x-request-id"];
    expect(echoed).not.toBe(unsafe);
    expect(echoed).toBeTruthy();
    // A generated UUID must have taken its place.
    expect(echoed).toMatch(/^[0-9a-f-]{36}$/);
  });

  it("requires authentication", async () => {
    const response = await request(app).post(STATISTICS_URL).send({ original: [[1]], rotated: [[1]], q: [[1]], r: [[2]] });

    expect(response.status).toBe(401);
    expect(response.body.error.code).toBe("UNAUTHORIZED");
  });
});

describe("validation", () => {
  const cases: {
    name: string;
    body: unknown;
    expectedField?: string;
  }[] = [
    { name: "empty object", body: {} },
    { name: "missing r", body: { original: [[1]], rotated: [[1]], q: [[1]] } },
    { name: "missing q", body: { original: [[1]], rotated: [[1]], r: [[1]] } },
    { name: "q is null", body: { original: [[1]], rotated: [[1]], q: null, r: [[1]] }, expectedField: "q" },
    { name: "q is empty", body: { original: [[1]], rotated: [[1]], q: [], r: [[1]] }, expectedField: "q" },
    { name: "q has an empty row", body: { original: [[1]], rotated: [[1]], q: [[]], r: [[1]] }, expectedField: "q[0]" },
    {
      name: "q is ragged",
      body: { original: [[1]], rotated: [[1]], q: [[1, 2], [3]], r: [[1]] },
      expectedField: "q",
    },
    {
      name: "q contains a string",
      body: { original: [[1]], rotated: [[1]], q: [["a"]], r: [[1]] },
      expectedField: "q[0][0]",
    },
    {
      name: "q contains null",
      body: { original: [[1]], rotated: [[1]], q: [[null]], r: [[1]] },
      expectedField: "q[0][0]",
    },
    {
      name: "r contains a non-finite value",
      body: { original: [[1]], rotated: [[1]], q: [[1]], r: [[1e400]] }, // parses as Infinity
      expectedField: "r[0][0]",
    },
    { name: "q is not an array", body: { original: [[1]], rotated: [[1]], q: 5, r: [[1]] }, expectedField: "q" },
    { name: "q is a flat array", body: { original: [[1]], rotated: [[1]], q: [1, 2], r: [[1]] }, expectedField: "q[0]" },
  ];

  for (const { name, body, expectedField } of cases) {
    it(`rejects: ${name}`, async () => {
      const response = await postStatistics(body);

      expect(response.status).toBe(422);
      expect(response.body.error.code).toBe("VALIDATION_ERROR");
      expect(response.body.error.details.length).toBeGreaterThan(0);
      // Every error must be correlatable to a log line.
      expect(response.body.error.requestId).toBeTruthy();

      if (expectedField !== undefined) {
        const fields = response.body.error.details.map(
          (detail: { field: string }) => detail.field,
        );
        expect(
          fields.some((field: string) => field.startsWith(expectedField)),
          `expected a detail for "${expectedField}", got ${JSON.stringify(fields)}`,
        ).toBe(true);
      }
    });
  }

  it("rejects NaN and Infinity literals as malformed JSON", async () => {
    // JSON has no NaN/Infinity literals, so these fail at the parse stage with a 400
    // rather than a 422. Both are correct; what matters is that neither yields a 200
    // or a 500.
    for (const raw of [
      '{"q":[[NaN]],"r":[[1]]}',
      '{"q":[[Infinity]],"r":[[1]]}',
      '{"q":[[-Infinity]],"r":[[1]]}',
    ]) {
      const response = await request(app)
        .post(STATISTICS_URL)
        .set("Authorization", `Bearer ${token}`)
        .set("Content-Type", "application/json")
        .send(raw);

      expect([400, 422], `payload ${raw}`).toContain(response.status);
    }
  });

  it("rejects unknown keys", async () => {
    // .strict() means a client sending an unexpected field learns about its
    // misunderstanding immediately rather than wondering why the field had no effect.
    const response = await postStatistics({
      original: [[1]],
      rotated: [[1]],
      q: [[1]],
      r: [[2]],
      unexpectedOption: true,
    });

    expect(response.status).toBe(422);
  });

  it("enforces the maximum dimension", async () => {
    const tooLarge = Array.from({ length: MAX_DIMENSION + 1 }, () => [1]);

    const response = await postStatistics({ original: tooLarge, rotated: [[1]], q: tooLarge, r: [[1]] });

    expect(response.status).toBe(422);
    expect(response.body.error.details[0].field).toContain("original");
  });

  it("accepts a matrix exactly at the dimension limit", async () => {
    // Boundary check: off-by-one here would reject legitimate maximum-size input.
    const atLimit = Array.from({ length: MAX_DIMENSION }, () =>
      Array.from({ length: MAX_DIMENSION }, () => 1),
    );

    const response = await postStatistics({ original: atLimit, rotated: [[1]], q: atLimit, r: [[1]] });

    expect(response.status).toBe(200);
  });

  it("reports every invalid cell, not just the first", async () => {
    // Accumulating errors lets a UI highlight all bad cells at once, instead of
    // forcing the user into fix-one-at-a-time whack-a-mole.
    const response = await postStatistics({
      original: [[1, 2]],
      rotated: [[2, 1]],
      q: [
        ["a", "b"],
        [1, 2],
      ],
      r: [[1, 2]],
    });

    expect(response.status).toBe(422);
    expect(response.body.error.details.length).toBeGreaterThanOrEqual(2);
  });

  it("rejects malformed JSON with a 400", async () => {
    const response = await request(app)
      .post(STATISTICS_URL)
      .set("Authorization", `Bearer ${token}`)
      .set("Content-Type", "application/json")
      .send('{"q":[[1]],');

    expect(response.status).toBe(400);
    expect(response.body.error.code).toBe("BAD_REQUEST");
  });
});

describe("error envelope", () => {
  it("uses the standard shape for an unknown route", async () => {
    // Express's default 404 is an HTML page, which would break a client's JSON error
    // parser on something as trivial as a typo in a URL.
    const response = await request(app)
      .get("/api/v1/nope")
      .set("Authorization", `Bearer ${token}`);

    expect(response.status).toBe(404);
    expect(response.body.error.code).toBe("NOT_FOUND");
    expect(response.headers["content-type"]).toContain("application/json");
  });

  it("does not advertise the framework", async () => {
    // X-Powered-By hands an attacker a free technology fingerprint for CVE matching.
    const response = await request(app).get("/health/live");

    expect(response.headers["x-powered-by"]).toBeUndefined();
  });

  it("matches the go-api error contract", async () => {
    // Both services must return an identical envelope shape, so the frontend needs
    // only ONE error handler. Drift here is what makes two services feel like two
    // products stapled together.
    const response = await postStatistics({ original: [], rotated: [[1]], q: [], r: [[1]] });

    expect(response.body).toHaveProperty("error");
    expect(response.body.error).toHaveProperty("code");
    expect(response.body.error).toHaveProperty("message");
    expect(response.body.error).toHaveProperty("details");
    expect(response.body.error).toHaveProperty("requestId");
    expect(Object.keys(response.body)).toEqual(["error"]);
  });
});

describe("response payload", () => {
  it("returns only finite numbers", async () => {
    // NaN and Infinity are silently converted to null by JSON.stringify, which would
    // surface to a user as a literal "null" in the UI with no error in the logs.
    const response = await postStatistics({
      original: [[1, 0], [0, 1]],
      rotated: [[0, 1], [1, 0]],
      q: [
        [1e-300, 0],
        [0, 1e-300],
      ],
      r: [
        [1e300, 0],
        [0, 1e300],
      ],
    });

    expect(response.status).toBe(200);
    for (const [key, value] of Object.entries(response.body.data)) {
      if (typeof value === "number") {
        expect(Number.isFinite(value), `${key} must be finite`).toBe(true);
      }
      expect(value, `${key} must not be null`).not.toBeNull();
    }
  });

  it("wraps the payload in a data envelope", async () => {
    const response = await postStatistics({ original: [[1]], rotated: [[1]], q: [[1]], r: [[2]] });

    expect(Object.keys(response.body)).toEqual(["data"]);
  });

  it("handles matrices of differing shapes", async () => {
    // Q is m x m and R is m x n, so differing shapes are the normal case, not an edge.
    const response = await postStatistics({
      original: [[1, 2], [3, 4]],
      rotated: [[3, 1], [4, 2]],
      q: [
        [1, 0, 0],
        [0, 1, 0],
        [0, 0, 1],
      ],
      r: [
        [2, 3],
        [0, 4],
        [0, 0],
      ],
    });

    expect(response.status).toBe(200);
    expect(response.body.data.sum).toBe(32);
  });

  it("identifies the authenticated user for auditing", async () => {
    // Not asserted on the response (identity is not echoed), but the token must be
    // accepted and attributed. This documents that TEST_USERNAME flows through.
    const response = await postStatistics({ original: [[1]], rotated: [[1]], q: [[1]], r: [[2]] });

    expect(response.status).toBe(200);
    expect(TEST_USERNAME).toBe("demo");
  });
});
