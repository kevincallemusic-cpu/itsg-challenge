import { z } from "zod";
import { AppError, type FieldError } from "../errors/app-error.js";

const matrixEntrySchema = z
  .number({ message: "must be a number" })
  .finite("must be a finite number (not NaN or Infinity)");

function matrixSchema(label: string, maxDimension: number) {
  return z
    .array(z.array(matrixEntrySchema).min(1, `${label} rows must not be empty`))
    .min(1, `${label} must contain at least one row`)
    .max(maxDimension, `${label} must not have more than ${maxDimension} rows`)
    .refine(
      (matrix) => (matrix[0]?.length ?? 0) <= maxDimension,
      `${label} must not have more than ${maxDimension} columns`,
    )
    .refine(
      (matrix) => {
        const width = matrix[0]?.length ?? 0;
        return matrix.every((row) => row.length === width);
      },
      { message: `${label} must be rectangular: every row must have the same length` },
    );
}

export function buildStatisticsRequestSchema(maxDimension: number) {
  return z
    .object({
      original: matrixSchema("original", maxDimension),
      rotated: matrixSchema("rotated", maxDimension),
      q: matrixSchema("q", maxDimension),
      r: matrixSchema("r", maxDimension),
    })
    .strict();
}

export type StatisticsRequest = z.infer<ReturnType<typeof buildStatisticsRequestSchema>>;

export function toValidationError(error: z.ZodError): AppError {
  const details: FieldError[] = error.issues.map((issue) => ({
    field: formatPath(issue.path),
    message: issue.message,
  }));

  return AppError.validation("request payload failed validation", details);
}

function formatPath(path: readonly PropertyKey[]): string {
  if (path.length === 0) {
    return "body";
  }

  return path.reduce<string>((acc, segment, index) => {
    if (typeof segment === "number") {
      return `${acc}[${segment}]`;
    }
    return index === 0 ? String(segment) : `${acc}.${String(segment)}`;
  }, "");
}
