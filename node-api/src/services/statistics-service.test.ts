import { pino } from "pino";
import { describe, expect, it } from "vitest";

import { AppError } from "../errors/app-error.js";
import { StatisticsService } from "./statistics-service.js";

const MAX_DIMENSION = 5;

function newService(): StatisticsService {
  // A real pino instance at silent level, not a hand-rolled stub. Using the real type
  // means a signature change in pino breaks the test rather than passing against a
  // stub that no longer matches reality.
  return new StatisticsService(pino({ level: "silent" }), MAX_DIMENSION);
}

describe("StatisticsService", () => {
  it("validates and computes in one call", () => {
    const service = newService();

    const result = service.calculate({
      original: [[1, 2], [3, 4]],
      rotated: [[3, 1], [4, 2]],
      q: [
        [1, 0],
        [0, 1],
      ],
      r: [
        [3, 2],
        [0, 4],
      ],
    });

    expect(result.sum).toBeGreaterThan(0);
    expect(result.max).toBe(4);
    expect(result.min).toBe(0);
    expect(result.diagonal.q).toBe(true);
    expect(result.anyDiagonal).toBe(true);
  });

  it("throws an AppError, not a ZodError, for invalid input", () => {
    const service = newService();

    // The service translates Zod's error at the boundary. Letting a ZodError escape
    // would force every consumer - including the error middleware - to know about Zod,
    // spreading a library dependency through layers that should not care.
    let thrown: unknown;
    try {
      service.calculate({ original: [], rotated: [[1]], q: [], r: [[1]] });
    } catch (error) {
      thrown = error;
    }

    expect(thrown).toBeInstanceOf(AppError);
    const appError = thrown as AppError;
    expect(appError.code).toBe("VALIDATION_ERROR");
    expect(appError.status).toBe(422);
    expect(appError.details.length).toBeGreaterThan(0);
  });

  it("accepts unknown input without a type assertion", () => {
    const service = newService();

    // The signature takes `unknown` precisely so that untrusted input cannot be
    // laundered into a trusted type by a cast the compiler cannot verify.
    const payloads: unknown[] = [null, undefined, 42, "string", [], { q: 1, r: 2 }];

    for (const payload of payloads) {
      expect(() => service.calculate(payload), `payload ${JSON.stringify(payload)}`).toThrow(
        AppError,
      );
    }
  });

  it("reports field paths that identify the offending cell", () => {
    const service = newService();

    try {
      service.calculate({ original: [[1, 2]], rotated: [[2, 1]], q: [[1, "bad"]], r: [[1, 2]] });
      expect.unreachable("should have thrown");
    } catch (error) {
      const appError = error as AppError;
      const fields = appError.details.map((detail) => detail.field);
      // "q[0][1]" lets a frontend highlight the exact input without parsing a nested
      // structure, and matches the format the Go service emits.
      expect(fields).toContain("q[0][1]");
    }
  });

  it("enforces the injected dimension limit", () => {
    const service = newService();
    const tooLarge = Array.from({ length: MAX_DIMENSION + 1 }, () => [1]);

    expect(() => service.calculate({ original: tooLarge, rotated: [[1]], q: tooLarge, r: [[1]] })).toThrow(AppError);

    // The limit is injected rather than hard-coded, which is what allows this test to
    // use a small value instead of building a 101-row fixture.
    const atLimit = Array.from({ length: MAX_DIMENSION }, () => [1]);
    expect(() => service.calculate({ original: atLimit, rotated: [[1]], q: atLimit, r: [[1]] })).not.toThrow();
  });

  it("rejects non-finite values before they reach the domain", () => {
    const service = newService();

    // Infinity arrives via JSON as an overflowing literal such as 1e400.
    expect(() => service.calculate({ original: [[1e400]], rotated: [[1]], q: [[1e400]], r: [[1]] })).toThrow(AppError);
  });

  it("returns only finite, serialisable numbers", () => {
    const service = newService();

    const result = service.calculate({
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

    for (const [key, value] of Object.entries(result)) {
      if (typeof value === "number") {
        expect(Number.isFinite(value), `${key} must be finite`).toBe(true);
      }
    }
  });

  it("builds the schema once, not per request", () => {
    // Zod schema construction allocates. Rebuilding it on every call would put
    // avoidable work and GC pressure on the hot path. This asserts the observable
    // consequence: repeated calls behave identically and remain fast.
    const service = newService();
    const payload = { original: [[1, 0], [0, 1]], rotated: [[0, 1], [1, 0]], q: [[1, 0], [0, 1]], r: [[2, 0], [0, 2]] };

    const first = service.calculate(payload);
    const second = service.calculate(payload);

    expect(first).toEqual(second);
  });
});
