import express, { type Express } from "express";
import request from "supertest";
import { describe, expect, it } from "vitest";

import { AppError } from "../errors/app-error.js";
import { buildErrorHandler, notFoundHandler } from "./error-handler.js";
import { requestId } from "./request-id.js";

/** Captures log calls so we can assert on severity routing. */
function recordingLogger() {
  const errors: object[] = [];
  const warns: object[] = [];
  return {
    errors,
    warns,
    logger: {
      error: (obj: object) => {
        errors.push(obj);
      },
      warn: (obj: object) => {
        warns.push(obj);
      },
    },
  };
}

/** Builds an app whose single route throws whatever is supplied. */
function appThatThrows(
  thrown: unknown,
  logger: Parameters<typeof buildErrorHandler>[0],
): Express {
  const app = express();
  app.use(requestId);
  app.use(express.json({ limit: "1kb" }));
  app.get("/boom", () => {
    throw thrown;
  });
  app.post("/echo", (_req, res) => {
    res.status(200).json({ ok: true });
  });
  app.use(notFoundHandler);
  app.use(buildErrorHandler(logger));
  return app;
}

describe("error handler", () => {
  it("renders an AppError with its code, status and details", async () => {
    const { logger } = recordingLogger();
    const app = appThatThrows(
      AppError.validation("bad input", [{ field: "q", message: "is required" }]),
      logger,
    );

    const response = await request(app).get("/boom");

    expect(response.status).toBe(422);
    expect(response.body.error.code).toBe("VALIDATION_ERROR");
    expect(response.body.error.message).toBe("bad input");
    expect(response.body.error.details).toEqual([{ field: "q", message: "is required" }]);
    expect(response.body.error.requestId).toBeTruthy();
  });

  it("omits the details key when there are none", async () => {
    const { logger } = recordingLogger();
    const app = appThatThrows(AppError.notFound("nope"), logger);

    const response = await request(app).get("/boom");

    expect(response.status).toBe(404);
    expect(response.body.error).not.toHaveProperty("details");
  });

  /**
   * A 500 must never expose internal detail. An internal message routinely contains
   * hostnames, file paths or connection strings - valuable reconnaissance for an
   * attacker and meaningless to a legitimate client.
   */
  it("does not leak internal details or credentials on a 500", async () => {
    const secret = "postgres://admin:hunter2@internal-db.prod.local:5432";
    const { logger } = recordingLogger();
    const app = appThatThrows(new Error(`connection failed: ${secret}`), logger);

    const response = await request(app).get("/boom");

    expect(response.status).toBe(500);
    const serialised = JSON.stringify(response.body);
    expect(serialised, "SECURITY FAILURE: internal detail leaked").not.toContain(secret);
    expect(serialised, "SECURITY FAILURE: credential leaked").not.toContain("hunter2");
    expect(response.body.error.message).toContain("internal error occurred");
  });

  it("normalises any truthy thrown value, not just Errors", async () => {
    // JavaScript permits throwing anything. A handler that assumes `error.message`
    // exists will itself throw while handling the original error, so the normaliser
    // accepts `unknown` rather than `Error`.
    for (const thrown of ["a string", 42, { plain: "object" }, [], true]) {
      const { logger } = recordingLogger();
      const app = appThatThrows(thrown, logger);

      const response = await request(app).get("/boom");

      expect(response.status, `thrown value: ${JSON.stringify(thrown)}`).toBe(500);
      expect(response.body.error.code).toBe("INTERNAL_ERROR");
    }
  });

  /**
   * Documents a genuine Express quirk discovered while writing these tests.
   *
   * Express decides whether to route to error middleware based on the TRUTHINESS of
   * the value passed to next(). So `throw null` and `throw undefined` are treated as
   * "no error at all", and the request falls through to the 404 handler instead of
   * producing a 500.
   *
   * This is not a bug in our code and cannot be fixed from the error handler - by the
   * time it would run, Express has already decided not to call it. It is captured here
   * because the behaviour is surprising, and someone debugging a mysterious 404 in
   * future deserves to find this test rather than rediscover it. The practical lesson
   * is to always throw an Error (or an AppError), never a bare value.
   */
  it("falls through to 404 when a falsy value is thrown (Express behaviour)", async () => {
    for (const thrown of [null, undefined, 0, "", false]) {
      const { logger } = recordingLogger();
      const app = appThatThrows(thrown, logger);

      const response = await request(app).get("/boom");

      expect(
        response.status,
        `Express ignores falsy thrown values, so ${JSON.stringify(thrown)} yields a 404`,
      ).toBe(404);
    }
  });

  it("logs 5xx at error level and 4xx at warn level", async () => {
    // Severity routing is what lets alerting key on level. Logging routine 4xx at
    // error level floods the logs with noise an on-call engineer learns to ignore -
    // which is how real alerts get missed.
    const serverSide = recordingLogger();
    await request(appThatThrows(new Error("boom"), serverSide.logger)).get("/boom");
    expect(serverSide.errors).toHaveLength(1);
    expect(serverSide.warns).toHaveLength(0);

    const clientSide = recordingLogger();
    await request(appThatThrows(AppError.validation("bad"), clientSide.logger)).get("/boom");
    expect(clientSide.warns).toHaveLength(1);
    expect(clientSide.errors).toHaveLength(0);
  });

  it("includes correlation context in the log entry", async () => {
    const { logger, errors } = recordingLogger();
    const app = appThatThrows(new Error("boom"), logger);

    await request(app).get("/boom").set("X-Request-ID", "trace-999");

    const entry = errors[0] as Record<string, unknown>;
    expect(entry.requestId).toBe("trace-999");
    expect(entry.method).toBe("GET");
    expect(entry.path).toBe("/boom");
    expect(entry.status).toBe(500);
  });

  it("advertises the Bearer scheme on a 401", async () => {
    const { logger } = recordingLogger();
    const app = appThatThrows(AppError.unauthorized("nope"), logger);

    const response = await request(app).get("/boom");

    expect(response.headers["www-authenticate"]).toContain("Bearer");
  });

  it("translates malformed JSON into a 400", async () => {
    // Express's body parser throws a SyntaxError. Without translating it, a trailing
    // comma in a client's request body would surface as a 500 - blaming us for their
    // mistake and triggering a false alert.
    const { logger } = recordingLogger();
    const app = appThatThrows(new Error("unused"), logger);

    const response = await request(app)
      .post("/echo")
      .set("Content-Type", "application/json")
      .send('{"broken":');

    expect(response.status).toBe(400);
    expect(response.body.error.code).toBe("BAD_REQUEST");
  });

  it("translates an oversized body into a 400", async () => {
    // body-parser signals this with type "entity.too.large". It is a client error, not
    // a server fault.
    const { logger } = recordingLogger();
    const app = appThatThrows(new Error("unused"), logger);

    const oversized = { data: "x".repeat(5000) }; // limit is 1kb

    const response = await request(app)
      .post("/echo")
      .set("Content-Type", "application/json")
      .send(oversized);

    expect([400, 413]).toContain(response.status);
    expect(response.body.error.code).toBe("BAD_REQUEST");
  });

  it("produces the standard envelope for an unmatched route", async () => {
    const { logger } = recordingLogger();
    const app = appThatThrows(new Error("unused"), logger);

    const response = await request(app).get("/no-such-route");

    expect(response.status).toBe(404);
    expect(response.body.error.code).toBe("NOT_FOUND");
    expect(response.headers["content-type"]).toContain("application/json");
  });

  it("does not attempt to write headers after the response has started", async () => {
    // Trying to set a status after streaming has begun throws INSIDE the error
    // handler, turning one failure into two - with the second obscuring the first.
    const { logger } = recordingLogger();

    const app = express();
    app.use(requestId);
    app.get("/partial", (_req, res) => {
      res.status(200);
      res.write('{"partial":');
      throw new Error("failed midway through the response");
    });
    app.use(buildErrorHandler(logger));

    // The request must terminate rather than hang or crash the process.
    const response = await request(app).get("/partial");
    expect(response.status).toBe(200);
  });
});

describe("AppError", () => {
  it("maps each code to the documented status", () => {
    expect(AppError.validation("x").status).toBe(422);
    expect(AppError.badRequest("x").status).toBe(400);
    expect(AppError.unauthorized("x").status).toBe(401);
    expect(AppError.notFound("x").status).toBe(404);
    expect(AppError.internal("x").status).toBe(500);
  });

  it("returns the same instance when normalising an AppError", () => {
    // Re-wrapping would lose the original code and turn a deliberate 422 into a 500.
    const original = AppError.validation("x");
    expect(AppError.from(original)).toBe(original);
  });

  it("preserves the cause for logging without serialising it", () => {
    const cause = new Error("inner detail");
    const error = AppError.internal("outer", cause);

    expect(error.cause).toBe(cause);
    // The cause must not appear in the JSON representation.
    expect(JSON.stringify({ ...error })).not.toContain("inner detail");
  });

  it("is an instance of both AppError and Error", () => {
    // Required for `instanceof` checks and for the error handler's narrowing to work.
    const error = AppError.validation("x");
    expect(error).toBeInstanceOf(AppError);
    expect(error).toBeInstanceOf(Error);
    expect(error.name).toBe("AppError");
  });
});
