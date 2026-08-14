import type { NextFunction, Request, Response } from "express";
import { describe, expect, it } from "vitest";

import { requestId, type RequestWithId } from "./request-id.js";

/**
 * These are direct unit tests, deliberately bypassing HTTP.
 *
 * Node's own http module refuses to SEND a header containing control characters, so
 * the most dangerous log-injection payloads (raw newlines, null bytes) cannot be
 * exercised through supertest at all. Calling the middleware directly is the only way
 * to prove the guard handles them - and the guard must not be removed just because
 * the runtime happens to provide a second line of defence today.
 */

interface Harness {
  req: RequestWithId;
  headers: Record<string, string>;
  nextCalled: boolean;
}

function invokeMiddleware(inboundHeader?: string): Harness {
  const headers: Record<string, string> = {};
  let nextCalled = false;

  const req = {
    get: (name: string): string | undefined =>
      name.toLowerCase() === "x-request-id" ? inboundHeader : undefined,
  } as unknown as RequestWithId;

  const res = {
    setHeader: (name: string, value: string): void => {
      headers[name] = value;
    },
  } as unknown as Response;

  const next: NextFunction = () => {
    nextCalled = true;
  };

  requestId(req as Request, res, next);

  return { req, headers, nextCalled };
}

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

describe("requestId", () => {
  it("generates a UUID when no id is supplied", () => {
    const { req, headers, nextCalled } = invokeMiddleware();

    expect(req.requestId).toMatch(UUID_PATTERN);
    expect(headers["X-Request-ID"]).toBe(req.requestId);
    expect(nextCalled).toBe(true);
  });

  it("honours a safe inbound id so tracing spans both services", () => {
    // The Go API generates the id and forwards it. Overwriting it here would silently
    // break distributed tracing while still appearing to work.
    const safeIds = [
      "550e8400-e29b-41d4-a716-446655440000",
      "trace-abc-123",
      "req_1.2.3",
      "ABC123",
    ];

    for (const id of safeIds) {
      const { req, headers } = invokeMiddleware(id);
      expect(req.requestId, `"${id}" should be preserved`).toBe(id);
      expect(headers["X-Request-ID"]).toBe(id);
    }
  });

  it("replaces an unsafe inbound id with a generated one", () => {
    const unsafeIds: { name: string; value: string }[] = [
      // Newline injection: would let an attacker forge whole log entries, making the
      // audit trail untrustworthy.
      { name: "newline", value: "abc\ndef" },
      { name: "carriage return", value: "abc\rdef" },
      { name: "CRLF", value: "abc\r\ndef" },
      // Our logs are JSON, so an unescaped quote could break log parsing entirely.
      { name: "json injection", value: 'abc","level":"FATAL' },
      // ANSI escapes can corrupt the terminal of whoever reads the logs.
      { name: "ansi escape", value: "abc\u001b[31mred" },
      { name: "null byte", value: "abc\u0000def" },
      { name: "space", value: "abc def" },
      { name: "slash", value: "../../etc/passwd" },
      { name: "unicode", value: "abc\u202Edef" },
      // An unbounded value could be used to inflate log volume and storage cost.
      { name: "too long", value: "a".repeat(129) },
      { name: "empty", value: "" },
    ];

    for (const { name, value } of unsafeIds) {
      const { req, headers } = invokeMiddleware(value);

      expect(req.requestId, `"${name}" must not be echoed`).not.toBe(value);
      expect(req.requestId, `"${name}" must be replaced by a UUID`).toMatch(UUID_PATTERN);
      expect(headers["X-Request-ID"]).toBe(req.requestId);
    }
  });

  it("accepts an id exactly at the length limit", () => {
    // Boundary check: an off-by-one would reject legitimate ids.
    const atLimit = "a".repeat(128);
    const { req } = invokeMiddleware(atLimit);

    expect(req.requestId).toBe(atLimit);
  });

  it("always calls next so the chain continues", () => {
    // A middleware that fails to call next silently hangs every request until the
    // client times out - a failure mode with no error message anywhere.
    for (const value of [undefined, "safe-id", "unsafe\nid"]) {
      const { nextCalled } = invokeMiddleware(value);
      expect(nextCalled).toBe(true);
    }
  });
});
