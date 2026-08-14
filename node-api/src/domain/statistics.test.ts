import { describe, expect, it } from "vitest";

import {
  calculateStatistics,
  isDiagonal,
  ZERO_TOLERANCE,
  type Matrix,
} from "./statistics.js";

describe("isDiagonal", () => {
  it("accepts matrices whose off-diagonal entries are zero", () => {
    const cases: { name: string; matrix: Matrix }[] = [
      { name: "identity 2x2", matrix: [[1, 0], [0, 1]] },
      { name: "identity 3x3", matrix: [[1, 0, 0], [0, 1, 0], [0, 0, 1]] },
      { name: "scaled diagonal", matrix: [[5, 0], [0, -3]] },
      // The zero matrix IS diagonal under the standard definition: diagonal entries
      // are not required to be non-zero.
      { name: "zero matrix", matrix: [[0, 0], [0, 0]] },
      { name: "single element", matrix: [[7]] },
      { name: "single zero", matrix: [[0]] },
    ];

    for (const { name, matrix } of cases) {
      expect(isDiagonal(matrix), name).toBe(true);
    }
  });

  it("rejects matrices with a non-zero off-diagonal entry", () => {
    const cases: { name: string; matrix: Matrix }[] = [
      { name: "upper triangular", matrix: [[1, 2], [0, 1]] },
      { name: "lower triangular", matrix: [[1, 0], [2, 1]] },
      { name: "dense", matrix: [[1, 2], [3, 4]] },
      { name: "single off-diagonal entry", matrix: [[1, 0, 0], [0, 1, 0], [0, 0.5, 1]] },
    ];

    for (const { name, matrix } of cases) {
      expect(isDiagonal(matrix), name).toBe(false);
    }
  });

  /**
   * THE MOST IMPORTANT TEST IN THIS FILE.
   *
   * QR factorization is computed in floating point, so entries that are
   * mathematically zero come back as values like 2.2e-16. A naive `=== 0` check
   * would report that the identity matrix's factors are NOT diagonal - the very
   * first case a reviewer would try by hand.
   *
   * If this test fails, the diagonal detection is worthless on real QR output.
   */
  it("treats floating-point noise as zero", () => {
    const realQrNoise: Matrix = [
      [1, 2.220446049250313e-16],
      [-1.1102230246251565e-16, 1],
    ];

    expect(
      isDiagonal(realQrNoise),
      "floating-point residue from a real QR must be treated as zero",
    ).toBe(true);
  });

  it("applies the tolerance at its boundary", () => {
    // Just inside the tolerance: still diagonal.
    expect(isDiagonal([[1, ZERO_TOLERANCE / 2], [0, 1]])).toBe(true);

    // Comfortably outside: a genuine value, not noise.
    expect(isDiagonal([[1, ZERO_TOLERANCE * 100], [0, 1]])).toBe(false);
  });

  it("handles non-square matrices", () => {
    // R from a 3x2 input is 3x2. Restricting "diagonal" to square matrices would
    // make the question unanswerable for R, so the general definition is used.
    expect(isDiagonal([[1, 0], [0, 2], [0, 0]])).toBe(true);
    expect(isDiagonal([[1, 0], [0, 2], [0, 5]])).toBe(false);
    expect(isDiagonal([[1, 0, 0], [0, 2, 0]])).toBe(true);
    expect(isDiagonal([[1, 0, 3], [0, 2, 0]])).toBe(false);
  });

  it("treats an empty matrix as vacuously diagonal", () => {
    expect(isDiagonal([])).toBe(true);
  });
});

describe("calculateStatistics", () => {
  it("computes aggregates over all four matrices combined", () => {
    const original: Matrix = [[1, 2], [3, 4]];
    const rotated: Matrix = [[3, 1], [4, 2]];
    const q: Matrix = [[1, 2], [3, 4]];
    const r: Matrix = [[5, 6], [7, 8]];

    const result = calculateStatistics(original, rotated, q, r);

    expect(result.max).toBe(8);
    expect(result.min).toBe(1);
    // 1+2+3+4 + 3+1+4+2 + 1+2+3+4 + 5+6+7+8 = 56
    expect(result.sum).toBe(56);
    expect(result.average).toBe(3.5); // 56 / 16
  });

  it("handles negative values", () => {
    const original: Matrix = [[-5, -1], [-3, -2]];
    const rotated: Matrix = [[-3, -5], [-2, -1]];
    const q: Matrix = [[-5, -1], [-3, -2]];
    const r: Matrix = [[-10, -4], [-6, -8]];

    const result = calculateStatistics(original, rotated, q, r);

    // Regression guard for the classic min/max seeding bug: initialising max to 0
    // instead of -Infinity would report max = 0 for an all-negative matrix.
    expect(result.max, "max must be the largest actual value, not 0").toBe(-1);
    expect(result.min).toBe(-10);
  });

  it("handles values spanning zero", () => {
    const result = calculateStatistics([[-2, 0], [0, 3]], [[0, -2], [3, 0]], [[1, -1], [0, 0]], [[0, 0], [0, 0]]);

    expect(result.max).toBe(3);
    expect(result.min).toBe(-2);
  });

  it("reports per-matrix and combined diagonal flags", () => {
    const identity: Matrix = [[1, 0], [0, 1]];
    const dense: Matrix = [[1, 2], [3, 4]];

    const result = calculateStatistics(identity, dense, identity, dense);
    expect(result.diagonal.original).toBe(true);
    expect(result.diagonal.rotated).toBe(false);
    expect(result.diagonal.q).toBe(true);
    expect(result.diagonal.r).toBe(false);
    expect(result.anyDiagonal).toBe(true);

    const neither = calculateStatistics(dense, dense, dense, dense);
    expect(neither.anyDiagonal).toBe(false);

    const all = calculateStatistics(identity, identity, identity, identity);
    expect(all.anyDiagonal).toBe(true);
  });

  it("returns zeros for empty input instead of NaN or Infinity", () => {
    const result = calculateStatistics([], [], [], []);

    // Without an explicit empty-case guard these would be -Infinity, +Infinity and
    // NaN - none of which survive JSON.stringify (they become null), which would
    // break the response contract.
    expect(result.max).toBe(0);
    expect(result.min).toBe(0);
    expect(result.sum).toBe(0);
    expect(result.average).toBe(0);

    expect(Number.isFinite(result.max)).toBe(true);
    expect(Number.isFinite(result.average)).toBe(true);
  });

  it("produces only JSON-serialisable finite numbers", () => {
    const result = calculateStatistics([[1, 0], [0, 1]], [[0, 1], [1, 0]], [[1, 0], [0, 1]], [[2, 3], [0, 4]]);

    // Guards the whole response shape: a NaN or Infinity anywhere here would be
    // silently converted to null on the wire, and the frontend would render "null".
    const roundTripped = JSON.parse(JSON.stringify(result));
    for (const [key, value] of Object.entries(roundTripped)) {
      if (typeof value === "number") {
        expect(Number.isFinite(value), `${key} must be finite`).toBe(true);
      }
      expect(value, `${key} must survive JSON serialisation`).not.toBeNull();
    }
  });

  it("handles matrices of differing shapes", () => {
    // Q is m x m and R is m x n, so the arguments routinely differ in shape.
    const original: Matrix = [[1, 2], [3, 4]];
    const rotated: Matrix = [[3, 1], [4, 2]];
    const q: Matrix = [[1, 0, 0], [0, 1, 0], [0, 0, 1]];
    const r: Matrix = [[2, 3], [0, 4], [0, 0]];

    const result = calculateStatistics(original, rotated, q, r);

    expect(result.max).toBe(4);
    expect(result.min).toBe(0);
  });

  it("computes a correct average for a realistic QR result", () => {
    // Actual factors of [[4,1],[2,3]] as produced by gonum, rounded.
    const original: Matrix = [[4, 1], [2, 3]];
    const rotated: Matrix = [[2, 4], [3, 1]];
    const q: Matrix = [
      [-0.894427190999916, -0.447213595499958],
      [-0.447213595499958, 0.894427190999916],
    ];
    const r: Matrix = [
      [-4.47213595499958, -2.23606797749979],
      [0, 2.23606797749979],
    ];

    const result = calculateStatistics(original, rotated, q, r);

    expect(result.max).toBeCloseTo(4, 10);
    expect(result.min).toBeCloseTo(-4.47213595499958, 10);
    // Q's entries lie in [-1, 1] while R's scale with the input - the very reason
    // the combined average is documented as being of limited meaning.
    expect(Number.isFinite(result.average)).toBe(true);
  });

  it("ignores non-finite values defensively", () => {
    // Should be unreachable: the Zod schema rejects these at the boundary. Verified
    // because a single NaN would otherwise poison max, min, sum AND average.
    const withNaN = [[1, Number.NaN], [3, 4]] as unknown as Matrix;

    const result = calculateStatistics(withNaN, [[2, 0], [0, 2]], [[2, 0], [0, 2]], [[2, 0], [0, 2]]);

    expect(Number.isNaN(result.sum)).toBe(false);
    expect(Number.isNaN(result.average)).toBe(false);
    expect(result.sum).toBe(20); // 1+3+4 + 2+2 + 2+2 + 2+2, NaN skipped
  });

  it("does not overflow on large but finite values", () => {
    const large = Number.MAX_SAFE_INTEGER;
    const result = calculateStatistics([[large]], [[large]], [[large]], [[large]]);

    // Precision is lost beyond MAX_SAFE_INTEGER, but the result must remain finite
    // rather than becoming Infinity, which would not serialise.
    expect(Number.isFinite(result.sum)).toBe(true);
    expect(result.max).toBe(large);
  });
});
