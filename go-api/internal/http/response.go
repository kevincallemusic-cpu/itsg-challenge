package http

import (
	"errors"

	"github.com/gofiber/fiber/v2"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
)

type envelope struct {
	Data any `json:"data"`
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string              `json:"code"`
	Message   string              `json:"message"`
	Details   []apperr.FieldError `json:"details,omitempty"`
	RequestID string              `json:"requestId,omitempty"`
}

func respondOK(c *fiber.Ctx, data any) error {
	return c.Status(fiber.StatusOK).JSON(envelope{Data: data})
}

func normalizeError(err error) *apperr.Error {
	var fiberErr *fiber.Error
	if errors.As(err, &fiberErr) {
		return fromFiberError(fiberErr)
	}
	return apperr.From(err)
}

func statusFromError(err error) int {
	return normalizeError(err).HTTPStatus()
}

func ErrorHandler(c *fiber.Ctx, err error) error {
	ctx := c.UserContext()
	log := logging.FromContext(ctx)

	appErr := normalizeError(err)
	status := appErr.HTTPStatus()

	if status >= 500 {
		log.ErrorContext(ctx, "request failed", "code", appErr.Code, "status", status, "error", appErr.Error())
	} else {
		log.DebugContext(ctx, "request rejected", "code", appErr.Code, "status", status, "error", appErr.Error())
	}

	body := errorEnvelope{
		Error: errorBody{
			Code:      string(appErr.Code),
			Message:   clientSafeMessage(appErr, status),
			Details:   appErr.Details,
			RequestID: logging.RequestIDFromContext(ctx),
		},
	}

	if status == fiber.StatusUnauthorized {
		c.Set(fiber.HeaderWWWAuthenticate, `Bearer realm="itsg-go-api"`)
	}

	return c.Status(status).JSON(body)
}

func clientSafeMessage(appErr *apperr.Error, status int) string {
	if status >= 500 && appErr.Code == apperr.CodeInternal {
		return "an internal error occurred; contact support with the request id if it persists"
	}
	return appErr.Message
}

func fromFiberError(fiberErr *fiber.Error) *apperr.Error {
	switch fiberErr.Code {
	case fiber.StatusNotFound:
		return &apperr.Error{Code: apperr.CodeNotFound, Message: "the requested resource does not exist"}
	case fiber.StatusMethodNotAllowed:
		return apperr.BadRequest("this method is not allowed for the requested resource")
	case fiber.StatusRequestEntityTooLarge:
		return apperr.BadRequest("the request body is too large")
	case fiber.StatusUnauthorized:
		return apperr.Unauthorized(fiberErr.Message)
	default:
		if fiberErr.Code >= 400 && fiberErr.Code < 500 {
			return apperr.BadRequest(fiberErr.Message)
		}
		return apperr.Internal(fiberErr.Message).WithCause(fiberErr)
	}
}
