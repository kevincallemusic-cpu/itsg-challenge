/**
 * Application factory. Singleton at import time would break test isolation.
 */

import express, { type Express } from "express";
import type { Logger } from "pino";

import { StatisticsController } from "./controllers/statistics-controller.js";
import { authenticate } from "./middleware/authenticate.js";
import { buildErrorHandler, notFoundHandler } from "./middleware/error-handler.js";
import { requestId, type RequestWithId } from "./middleware/request-id.js";
import { StatisticsService } from "./services/statistics-service.js";

export interface AppDependencies {
  logger: Logger;
  jwtPublicKey: string;
  jwtIssuer: string;
  jwtAudience: string;
  maxMatrixDimension: number;
  version: string;
  startedAt?: Date;
}

export function createApp(deps: AppDependencies): Express {
  const app = express();
  const startedAt = deps.startedAt ?? new Date();

  app.disable("x-powered-by");
  app.set("trust proxy", 1);

  app.use(requestId);

  app.use(
    express.json({
      limit: "4mb",
      type: "application/json",
    }),
  );

  app.use((req, res, next) => {
    const request = req as RequestWithId;
    const startTime = process.hrtime.bigint();

    res.on("finish", () => {
      const durationMs = Number(process.hrtime.bigint() - startTime) / 1_000_000;

      const context = {
        requestId: request.requestId,
        method: req.method,
        path: req.path,
        status: res.statusCode,
        durationMs: Math.round(durationMs),
        ip: req.ip,
      };

      if (res.statusCode >= 500) {
        deps.logger.error(context, "request completed");
      } else if (res.statusCode >= 400) {
        deps.logger.warn(context, "request completed");
      } else {
        deps.logger.info(context, "request completed");
      }
    });

    next();
  });

  app.get("/health/live", (_req, res) => {
    res.status(200).json({
      data: {
        status: "ok",
        version: deps.version,
        uptimeSeconds: Math.floor((Date.now() - startedAt.getTime()) / 1000),
      },
    });
  });

  const service = new StatisticsService(deps.logger, deps.maxMatrixDimension);
  const controller = new StatisticsController(service);

  const apiRouter = express.Router();
  apiRouter.use(authenticate({ publicKey: deps.jwtPublicKey, issuer: deps.jwtIssuer, audience: deps.jwtAudience }));
  apiRouter.post("/api/v1/statistics", controller.calculate);

  app.use(apiRouter);

  app.use(notFoundHandler);
  app.use(buildErrorHandler(deps.logger));

  return app;
}
