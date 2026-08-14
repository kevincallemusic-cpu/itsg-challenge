import { randomUUID } from "node:crypto";
import type { NextFunction, Request, Response } from "express";

export const REQUEST_ID_HEADER = "x-request-id";

const MAX_INBOUND_LENGTH = 128;
const SAFE_REQUEST_ID = /^[A-Za-z0-9._-]+$/;

export interface RequestWithId extends Request {
  requestId?: string;
}

export function requestId(req: RequestWithId, res: Response, next: NextFunction): void {
  const inbound = req.get(REQUEST_ID_HEADER);

  const id =
    inbound !== undefined &&
    inbound.length > 0 &&
    inbound.length <= MAX_INBOUND_LENGTH &&
    SAFE_REQUEST_ID.test(inbound)
      ? inbound
      : randomUUID();

  req.requestId = id;
  res.setHeader("X-Request-ID", id);

  next();
}
