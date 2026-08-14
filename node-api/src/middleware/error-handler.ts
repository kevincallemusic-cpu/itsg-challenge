import type { NextFunction, Request, Response } from "express";
import { AppError, type FieldError } from "../errors/app-error.js";
import type { RequestWithId } from "./request-id.js";
import type { AuthenticatedRequest } from "./authenticate.js";

interface ErrorEnvelope {
  error: {
    code: string;
    message: string;
    details?: FieldError[];
    requestId?: string;
  };
}

export function notFoundHandler(req: Request, _res: Response, next: NextFunction): void {
  next(AppError.notFound(`route ${req.method} ${req.path} does not exist`));
}

export function buildErrorHandler(logger: {
  error: (obj: object, msg: string) => void;
  warn: (obj: object, msg: string) => void;
}) {
  return function errorHandler(
    error: unknown,
    req: Request,
    res: Response,
    _next: NextFunction,
  ): void {
    const appError = normaliseError(error);
    const requestId = (req as RequestWithId).requestId;
    const username = (req as AuthenticatedRequest).username;

    const logContext = {
      requestId,
      username,
      method: req.method,
      path: req.path,
      code: appError.code,
      status: appError.status,
      err: appError.cause ?? appError,
    };

    if (appError.status >= 500) {
      logger.error(logContext, "request failed");
    } else {
      logger.warn(logContext, "request rejected");
    }

    if (res.headersSent) {
      res.end();
      return;
    }

    if (appError.status === 401) {
      res.setHeader("WWW-Authenticate", 'Bearer realm="itsg-node-api"');
    }

    const body: ErrorEnvelope = {
      error: {
        code: appError.code,
        message: clientSafeMessage(appError),
        ...(appError.details.length > 0 ? { details: appError.details } : {}),
        ...(requestId !== undefined ? { requestId } : {}),
      },
    };

    res.status(appError.status).json(body);
  };
}

function normaliseError(error: unknown): AppError {
  if (error instanceof AppError) {
    return error;
  }

  if (error instanceof SyntaxError && "status" in error && error.status === 400) {
    return AppError.badRequest("request body must be valid JSON", error);
  }

  if (
    typeof error === "object" &&
    error !== null &&
    "type" in error &&
    (error as { type?: string }).type === "entity.too.large"
  ) {
    return AppError.badRequest("request body is too large", error);
  }

  return AppError.from(error);
}

function clientSafeMessage(appError: AppError): string {
  if (appError.status >= 500) {
    return "an internal error occurred; contact support with the request id if it persists";
  }
  return appError.message;
}
