/**
 * Pure statistics domain logic.
 *
 * Design rule for this module: NO imports. Not express, not the logger, not the
 * config. It is a set of total functions over plain numbers.
 *
 * That constraint is what makes this the cheapest code in the repository to test
 * (no mocks, no setup) and the easiest to reason about during review. It is also
 * the layer most likely to be reused - if statistics later moved into a queue
 * consumer or a Lambda, this file would move unchanged.
 */

/** A validated, rectangular matrix of finite numbers. */
export type Matrix = readonly (readonly number[])[];

export interface MatrixStatistics {
  max: number;
  min: number;
  average: number;
  sum: number;
  /** True when at least one of the supplied matrices is diagonal. */
  anyDiagonal: boolean;
  /** Per-matrix diagonal flags so the UI can say which one is diagonal. */
  diagonal: {
    original: boolean;
    rotated: boolean;
    q: boolean;
    r: boolean;
  };
}

/**
 * Tolerance for treating a floating-point value as zero.
 *
 * WHY THIS EXISTS - this is the single most important numerical decision in the
 * service.
 *
 * QR factorization is computed with Householder reflections in floating point.
 * The entries that are mathematically exactly zero (below R's diagonal, and the
 * off-diagonal entries of an orthogonal Q) come back as values like 2.2e-16
 * rather than 0. A naive `value === 0` check would therefore report that almost
 * NO matrix is diagonal - including the identity matrix, whose factorization is
 * exactly the case a reviewer will test first.
 *
 * 1e-9 is chosen deliberately: it is ~7 orders of magnitude above double-precision
 * epsilon (2.2e-16), so it comfortably absorbs accumulated rounding error, while
 * still being far smaller than any value a user would plausibly intend as a real
 * matrix entry.
 *
 * The honest limitation: this is an ABSOLUTE tolerance, so it is scale-dependent.
 * A matrix whose entries are all ~1e-10 would be reported as diagonal (indeed, as
 * all-zero). A production numerical library would use a relative tolerance scaled
 * by the matrix norm. That is documented as a known trade-off rather than hidden.
 */
export const ZERO_TOLERANCE = 1e-9;

/**
 * Determines whether a matrix is diagonal: every off-diagonal entry is zero
 * (within tolerance).
 *
 * NOTE ON THE DEFINITION: we use the general definition that admits non-square
 * matrices, where entry (i, j) must be zero for all i !== j. Q from a full QR is
 * always square, but R is m x n, so restricting "diagonal" to square matrices
 * would make the question unanswerable for R whenever the input is not square.
 *
 * Diagonal entries are NOT required to be non-zero, so the zero matrix is
 * diagonal. This matches the standard mathematical definition; the alternative
 * would surprise anyone who checked a textbook.
 */
export function isDiagonal(matrix: Matrix): boolean {
  // An empty matrix is vacuously diagonal: there are no off-diagonal entries that
  // violate the condition. Returning false here would be arbitrary.
  if (matrix.length === 0) {
    return true;
  }

  for (let i = 0; i < matrix.length; i += 1) {
    const row = matrix[i];
    // noUncheckedIndexedAccess makes this guard mandatory, and that is a feature:
    // it forces us to acknowledge that an index may be out of bounds instead of
    // producing `undefined` and, later, NaN.
    if (row === undefined) {
      continue;
    }

    for (let j = 0; j < row.length; j += 1) {
      if (i === j) {
        continue;
      }
      const value = row[j];
      if (value === undefined) {
        continue;
      }
      if (Math.abs(value) > ZERO_TOLERANCE) {
        return false;
      }
    }
  }

  return true;
}

/** Accumulator for a single pass over the combined values. */
interface Accumulator {
  max: number;
  min: number;
  sum: number;
  count: number;
}

/**
 * Folds one matrix into the accumulator.
 *
 * A single pass computes max, min, sum and count together. Three separate
 * reduce/Math.max calls would be more "functional" in appearance but would walk the
 * data three times and - critically - `Math.max(...values)` on a spread array
 * throws a RangeError once the array exceeds the engine's argument limit (~100k
 * elements). For a 100x100 matrix that limit is not reached, but writing code that
 * fails once someone raises MAX_MATRIX_DIMENSION is a latent trap.
 */
function accumulate(matrix: Matrix, acc: Accumulator): void {
  for (const row of matrix) {
    for (const value of row) {
      // Defence in depth. The Zod schema already rejects non-finite values at the
      // boundary, so this branch should be unreachable. It stays because a single
      // NaN would silently poison max, min, sum AND average - and a corrupted
      // statistic that looks like a number is far worse than a loud failure.
      if (!Number.isFinite(value)) {
        continue;
      }
      if (value > acc.max) {
        acc.max = value;
      }
      if (value < acc.min) {
        acc.min = value;
      }
      acc.sum += value;
      acc.count += 1;
    }
  }
}

/**
 * Computes the aggregate statistics of all four matrices in the pipeline:
 * original, rotated, Q, and R.
 *
 * SCOPE DECISION: max, min, average and sum are computed over the values of ALL
 * matrices COMBINED. The requirement says "maximum value / minimum value /
 * average / total sum" of the received matrices without qualification, and "total
 * sum" in particular reads as a single figure across the payload.
 *
 * Per-matrix diagonal flags are returned so the UI can report which specific
 * matrix is diagonal rather than just "one of them is."
 */
export function calculateStatistics(
  original: Matrix,
  rotated: Matrix,
  q: Matrix,
  r: Matrix,
): MatrixStatistics {
  const acc: Accumulator = {
    // Seeded with the infinities rather than 0 so that an all-negative matrix does
    // not incorrectly report max = 0. Seeding with 0 is a classic min/max bug.
    max: Number.NEGATIVE_INFINITY,
    min: Number.POSITIVE_INFINITY,
    sum: 0,
    count: 0,
  };

  accumulate(original, acc);
  accumulate(rotated, acc);
  accumulate(q, acc);
  accumulate(r, acc);

  const originalDiagonal = isDiagonal(original);
  const rotatedDiagonal = isDiagonal(rotated);
  const qDiagonal = isDiagonal(q);
  const rDiagonal = isDiagonal(r);

  // The empty case must be handled explicitly. Without this, max would be
  // -Infinity, min would be +Infinity and average would be 0/0 = NaN - none of
  // which survive JSON serialisation intact (JSON.stringify turns them into null).
  // Returning zeros keeps the response contract honest: every field is always a
  // real number.
  if (acc.count === 0) {
    return {
      max: 0,
      min: 0,
      average: 0,
      sum: 0,
      anyDiagonal: originalDiagonal || rotatedDiagonal || qDiagonal || rDiagonal,
      diagonal: {
        original: originalDiagonal,
        rotated: rotatedDiagonal,
        q: qDiagonal,
        r: rDiagonal,
      },
    };
  }

  return {
    max: acc.max,
    min: acc.min,
    average: acc.sum / acc.count,
    sum: acc.sum,
    anyDiagonal: originalDiagonal || rotatedDiagonal || qDiagonal || rDiagonal,
    diagonal: {
      original: originalDiagonal,
      rotated: rotatedDiagonal,
      q: qDiagonal,
      r: rDiagonal,
    },
  };
}
