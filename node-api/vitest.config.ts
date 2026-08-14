import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    environment: "node",
    include: ["src/**/*.test.ts"],
    coverage: {
      provider: "v8",
      reporter: ["text", "lcov"],
      include: ["src/**/*.ts"],
      // Excluded from coverage with justification, rather than silently:
      //  - server.ts is the process entry point; it binds a port and installs signal
      //    handlers. It is verified by the smoke test, not by unit tests.
      //  - *.test.ts and type-only files contain no runtime statements to cover.
      exclude: ["src/server.ts", "src/**/*.test.ts", "src/**/types.ts"],
      thresholds: {
        // Thresholds FAIL THE BUILD rather than merely reporting. A coverage number
        // nobody enforces drifts downward on every rushed pull request.
        lines: 90,
        functions: 90,
        branches: 85,
        statements: 90,
      },
    },
  },
});
