/**
 * Process entry point — composition root.
 */

import { createApp } from "./app.js";
import { loadConfig } from "./config/index.js";
import { createLogger } from "./logging/logger.js";

const VERSION = process.env.APP_VERSION ?? "dev";
const SHUTDOWN_TIMEOUT_MS = 10_000;

function main(): void {
  const config = loadConfig();
  const logger = createLogger(config.env, config.logLevel);

  logger.info(
    {
      version: VERSION,
      env: config.env,
      port: config.port,
      maxMatrixDimension: config.maxMatrixDimension,
    },
    "starting node-api",
  );

  const app = createApp({
    logger,
    jwtPublicKey: config.jwtPublicKey,
    jwtIssuer: config.jwtIssuer,
    jwtAudience: config.jwtAudience,
    maxMatrixDimension: config.maxMatrixDimension,
    version: VERSION,
  });

  const server = app.listen(config.port, () => {
    logger.info({ port: config.port }, "http server listening");
  });

  let shuttingDown = false;

  const shutdown = (signal: string): void => {
    if (shuttingDown) {
      logger.warn({ signal }, "shutdown already in progress");
      return;
    }
    shuttingDown = true;

    logger.info({ signal, timeoutMs: SHUTDOWN_TIMEOUT_MS }, "shutdown signal received");

    server.close((error) => {
      if (error) {
        logger.error({ err: error }, "error during shutdown");
        process.exit(1);
      }
      logger.info("shutdown complete");
      process.exit(0);
    });

    setTimeout(() => {
      logger.warn("graceful shutdown timed out; forcing exit");
      process.exit(1);
    }, SHUTDOWN_TIMEOUT_MS).unref();
  };

  process.on("SIGTERM", () => shutdown("SIGTERM"));
  process.on("SIGINT", () => shutdown("SIGINT"));

  process.on("uncaughtException", (error) => {
    logger.error({ err: error }, "uncaught exception; exiting");
    process.exit(1);
  });

  process.on("unhandledRejection", (reason) => {
    logger.error({ err: reason }, "unhandled promise rejection; exiting");
    process.exit(1);
  });
}

main();
