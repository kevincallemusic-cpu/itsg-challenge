import { readFileSync } from "node:fs";

export interface Config {
  readonly env: string;
  readonly logLevel: string;
  readonly port: number;
  readonly jwtPublicKey: string;
  readonly jwtIssuer: string;
  readonly jwtAudience: string;
  readonly maxMatrixDimension: number;
  readonly isDevelopment: boolean;
}

class ConfigError extends Error {}

function readInt(key: string, fallback: number, problems: string[]): number {
  const raw = process.env[key];
  if (raw === undefined || raw === "") {
    return fallback;
  }
  const parsed = Number(raw);
  if (!Number.isInteger(parsed)) {
    problems.push(`${key} must be an integer, got "${raw}"`);
    return fallback;
  }
  return parsed;
}

export function loadConfig(): Config {
  const problems: string[] = [];

  const env = process.env.APP_ENV ?? "development";
  const logLevel = process.env.LOG_LEVEL ?? "info";
  const jwtIssuer = process.env.JWT_ISSUER ?? "itsg-go-api";
  const jwtAudience = process.env.JWT_AUDIENCE ?? "itsg-clients";

  const port = readInt("NODE_API_PORT", 3000, problems);
  if (port < 1 || port > 65535) {
    problems.push(`NODE_API_PORT must be between 1 and 65535, got ${port}`);
  }

  const maxMatrixDimension = readInt("MAX_MATRIX_DIMENSION", 100, problems);
  if (maxMatrixDimension < 1) {
    problems.push(`MAX_MATRIX_DIMENSION must be >= 1, got ${maxMatrixDimension}`);
  }

  const jwtPublicKeyPath = process.env.JWT_PUBLIC_KEY_PATH ?? "./keys/jwt_public.pem";
  let jwtPublicKey = "";
  try {
    jwtPublicKey = readFileSync(jwtPublicKeyPath, "utf8");
  } catch (error) {
    problems.push(
      `JWT_PUBLIC_KEY_PATH: could not read the public key at "${jwtPublicKeyPath}" ` +
        `(generate it with: cd go-api && go run ./cmd/genkeys -out ../keys). ` +
        `Cause: ${error instanceof Error ? error.message : String(error)}`,
    );
  }

  if (jwtPublicKey !== "") {
    if (jwtPublicKey.includes("PRIVATE KEY")) {
      problems.push(
        `JWT_PUBLIC_KEY_PATH points at a PRIVATE key ("${jwtPublicKeyPath}"). ` +
          `This service must only ever hold the public key.`,
      );
    } else if (!jwtPublicKey.includes("BEGIN PUBLIC KEY") && !jwtPublicKey.includes("BEGIN RSA PUBLIC KEY")) {
      problems.push(
        `JWT_PUBLIC_KEY_PATH does not point at a PEM-encoded public key.`,
      );
    }
  }

  if (problems.length > 0) {
    throw new ConfigError(problems.join("\n"));
  }

  return Object.freeze({
    env,
    logLevel,
    port,
    jwtPublicKey,
    jwtIssuer,
    jwtAudience,
    maxMatrixDimension,
    isDevelopment: env === "development",
  });
}
