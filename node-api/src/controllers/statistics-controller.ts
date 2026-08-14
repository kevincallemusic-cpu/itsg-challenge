import type { NextFunction, Request, Response } from "express";

import type { MatrixStatistics } from "../domain/statistics.js";
import type { StatisticsService } from "../services/statistics-service.js";

interface SuccessEnvelope<T> {
  data: T;
}

export class StatisticsController {
  constructor(private readonly service: StatisticsService) {}

  calculate = (req: Request, res: Response, next: NextFunction): void => {
    try {
      const statistics: MatrixStatistics = this.service.calculate(req.body);
      const body: SuccessEnvelope<MatrixStatistics> = { data: statistics };
      res.status(200).json(body);
    } catch (error) {
      next(error);
    }
  };
}
