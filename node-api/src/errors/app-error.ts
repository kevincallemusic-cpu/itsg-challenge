/**
 * Single error type mirroring go-api/internal/apperr.
 */

export const ErrorCode = {
  VALIDATION_ERROR: "VALIDATION_ERROR",
  BAD_REQUEST: "BAD_REQUEST",
  UNAUTHORIZED: "UNAUTHORIZED",
  NOT_FOUND: "NOT_FOUND",
  INTERNAL_ERROR: "INTERNAL_ERROR",
} as const;

export type ErrorCode = (typeof ErrorCode)[keyof typeof ErrorCode];

export interface FieldError {
  field: string;
  message: string;
}

const STATUS_BY_CODE: Record<ErrorCode, number> = {
  [ErrorCode.VALIDATION_ERROR]: 422,
  [ErrorCode.BAD_REQUEST]: 400,
  [ErrorCode.UNAUTHORIZED]: 401,
  [ErrorCode.NOT_FOUND]: 404,
  [ErrorCode.INTERNAL_ERROR]: 500,
};

export class AppError extends Error {
  readonly code: ErrorCode;
  readonly status: number;
  readonly details: FieldError[];
  override readonly cause?: unknown;

  private constructor(
    code: ErrorCode,
    message: string,
    details: FieldError[] = [],
    cause?: unknown,
  ) {
    super(message);
    this.name = "AppError";
    this.code = code;
    this.status = STATUS_BY_CODE[code];
    this.details = details;
    if (cause !== undefined) {
      this.cause = cause;
    }
    Error.captureStackTrace?.(this, AppError);
  }

  static validation(message: string, details: FieldError[] = []): AppError {
    return new AppError(ErrorCode.VALIDATION_ERROR, message, details);
  }

  static badRequest(message: string, cause?: unknown): AppError {
    return new AppError(ErrorCode.BAD_REQUEST, message, [], cause);
  }

  static unauthorized(message: string, cause?: unknown): AppError {
    return new AppError(ErrorCode.UNAUTHORIZED, message, [], cause);
  }

  static notFound(message: string): AppError {
    return new AppError(ErrorCode.NOT_FOUND, message);
  }

  static internal(message: string, cause?: unknown): AppError {
    return new AppError(ErrorCode.INTERNAL_ERROR, message, [], cause);
  }

  static from(error: unknown): AppError {
    if (error instanceof AppError) {
      return error;
    }
    if (error instanceof Error) {
      return AppError.internal(error.message, error);
    }
    return AppError.internal("an internal error occurred");
  }
}
