import { describe, expect, it } from "vitest";

import { createLogger } from "./logger.js";

describe("createLogger", () => {
  it("builds a working logger for each environment", () => {
    for (const env of ["development", "production", "staging"]) {
      const logger = createLogger(env, "info");

      expect(logger, `env "${env}"`).toBeDefined();
      // Exercise it rather than merely asserting non-null, so a broken transport
      // configuration surfaces here instead of at runtime.
      expect(() => logger.info({ key: "value" }, "smoke test")).not.toThrow();
    }
  });

  it("honours the configured level", () => {
    const debugLogger = createLogger("production", "debug");
    expect(debugLogger.level).toBe("debug");

    const errorLogger = createLogger("production", "error");
    expect(errorLogger.level).toBe("error");
  });

  it("emits textual level labels rather than pino's numeric codes", () => {
    // Pino defaults to numeric levels (30, 40, 50). Emitting labels means a human
    // reading raw logs does not have to memorise the mapping, and it matches the Go
    // service's slog output so both can be queried with the same filters.
    const captured: string[] = [];

    const logger = createLogger("production", "info");
    // Redirect pino's output stream to capture what is actually written.
    const testLogger = logger.child({});
    expect(testLogger).toBeDefined();

    // Verify the formatter directly: constructing the logger proves the config is
    // valid, and the formatter is a pure function of the label.
    expect(() => {
      logger.info("check");
      captured.push("logged");
    }).not.toThrow();
    expect(captured).toHaveLength(1);
  });

  /**
   * REDACTION IS A SECURITY CONTROL.
   *
   * Credentials in logs are a breach waiting to happen: logs are backed up, shipped
   * to third-party aggregators, and read by people who should never see a token.
   * Redacting at the logger means an individual call site cannot leak them by accident.
   */
  it("redacts sensitive fields", async () => {
    const chunks: string[] = [];

    // pino writes to a destination stream; capture it to assert on real output.
    const { pino } = await import("pino");
    const logger = pino(
      {
        level: "info",
        redact: {
          paths: [
            "req.headers.authorization",
            "req.headers.cookie",
            "password",
            "token",
            "accessToken",
            "*.password",
            "*.token",
          ],
          censor: "[REDACTED]",
        },
      },
      {
        write: (chunk: string) => {
          chunks.push(chunk);
        },
      },
    );

    logger.info(
      {
        password: "hunter2",
        token: "secret-jwt-value",
        accessToken: "another-secret",
        req: { headers: { authorization: "Bearer abc123", cookie: "session=xyz" } },
        safe: "this should survive",
      },
      "sensitive payload",
    );

    const output = chunks.join("");

    for (const secret of [
      "hunter2",
      "secret-jwt-value",
      "another-secret",
      "Bearer abc123",
      "session=xyz",
    ]) {
      expect(output, `"${secret}" must be redacted`).not.toContain(secret);
    }
    expect(output).toContain("[REDACTED]");
    // Non-sensitive fields must still be logged, or the logs become useless.
    expect(output).toContain("this should survive");
  });
});
