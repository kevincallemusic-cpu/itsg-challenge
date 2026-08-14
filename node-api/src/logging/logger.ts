import { pino, type Logger } from "pino";

export function createLogger(env: string, level: string): Logger {
  const isDevelopment = env === "development";

  return pino({
    level,

    messageKey: "msg",
    timestamp: pino.stdTimeFunctions.isoTime,

    formatters: {
      level: (label) => ({ level: label.toUpperCase() }),
    },

    redact: {
      paths: [
        "req.headers.authorization",
        "req.headers.cookie",
        "password",
        "token",
        "accessToken",
        "*.password",
        "*.token",
      ],
      censor: "[REDACTED]",
    },

    ...(isDevelopment
      ? {
          transport: {
            target: "pino/file",
            options: { destination: 1 },
          },
        }
      : {}),
  });
}
