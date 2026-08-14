import type { NextFunction, Request, Response } from "express";
import jwt from "jsonwebtoken";
import { AppError } from "../errors/app-error.js";

export interface AuthenticatedRequest extends Request {
  username?: string;
}

interface VerifierOptions {
  publicKey: string;
  issuer: string;
  audience: string;
}

export function authenticate({ publicKey, issuer, audience }: VerifierOptions) {
  return function authenticateRequest(
    req: AuthenticatedRequest,
    _res: Response,
    next: NextFunction,
  ): void {
    const header = req.get("authorization");

    if (header === undefined || header === "") {
      next(AppError.unauthorized("authorization header is required"));
      return;
    }

    const separatorIndex = header.indexOf(" ");
    const scheme = separatorIndex === -1 ? header : header.slice(0, separatorIndex);
    const token = separatorIndex === -1 ? "" : header.slice(separatorIndex + 1).trim();

    if (scheme.toLowerCase() !== "bearer") {
      next(AppError.unauthorized("authorization header must use the Bearer scheme"));
      return;
    }

    if (token === "") {
      next(AppError.unauthorized("bearer token is missing"));
      return;
    }

    try {
      const claims = jwt.verify(token, publicKey, {
        algorithms: ["RS256"],
        issuer,
        audience,
      });

      if (typeof claims === "string") {
        next(AppError.unauthorized("invalid token"));
        return;
      }

      const username = claims.username ?? claims.sub;
      if (typeof username !== "string" || username === "") {
        next(AppError.unauthorized("invalid token"));
        return;
      }

      req.username = username;
      next();
    } catch (error) {
      if (error instanceof jwt.TokenExpiredError) {
        next(AppError.unauthorized("token has expired", error));
        return;
      }
      next(AppError.unauthorized("invalid token", error));
    }
  };
}
