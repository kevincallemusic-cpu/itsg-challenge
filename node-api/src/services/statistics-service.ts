import type { Logger } from "pino";

import { calculateStatistics, type MatrixStatistics } from "../domain/statistics.js";
import { AppError } from "../errors/app-error.js";
import {
  buildStatisticsRequestSchema,
  toValidationError,
} from "../validation/statistics-schema.js";

export class StatisticsService {
  private readonly schema: ReturnType<typeof buildStatisticsRequestSchema>;

  constructor(
    private readonly logger: Logger,
    maxMatrixDimension: number,
  ) {
    this.schema = buildStatisticsRequestSchema(maxMatrixDimension);
  }

  calculate(payload: unknown): MatrixStatistics {
    const parsed = this.schema.safeParse(payload);

    if (!parsed.success) {
      throw toValidationError(parsed.error);
    }

    const { original, rotated, q, r } = parsed.data;

    const startedAt = performance.now();
    const statistics = calculateStatistics(original, rotated, q, r);
    const durationMs = performance.now() - startedAt;

    this.logger.debug(
      {
        originalRows: original.length,
        originalCols: original[0]?.length ?? 0,
        rotatedRows: rotated.length,
        rotatedCols: rotated[0]?.length ?? 0,
        qRows: q.length,
        qCols: q[0]?.length ?? 0,
        rRows: r.length,
        rCols: r[0]?.length ?? 0,
        durationMs: Math.round(durationMs * 1000) / 1000,
      },
      "statistics computed",
    );

    this.assertSerialisable(statistics);

    return statistics;
  }

  private assertSerialisable(statistics: MatrixStatistics): void {
    for (const [key, value] of Object.entries(statistics)) {
      if (typeof value === "number" && !Number.isFinite(value)) {
        throw AppError.internal(
          `computed statistic "${key}" is not a finite number`,
        );
      }
    }
  }
}
