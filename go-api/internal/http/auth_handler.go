package http

import (
	"github.com/gofiber/fiber/v2"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/auth"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
)

// AuthHandler serves the token endpoint.
//
// Dependencies are injected via the constructor rather than reached for through a
// package global. That is what makes this handler testable with a fake credential
// store, and it makes the handler's requirements visible in one place instead of
// hidden in its method bodies.
type AuthHandler struct {
	credentials auth.CredentialStore
	issuer      *auth.Issuer
}

// NewAuthHandler wires the auth handler.
func NewAuthHandler(credentials auth.CredentialStore, issuer *auth.Issuer) *AuthHandler {
	return &AuthHandler{credentials: credentials, issuer: issuer}
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	AccessToken string `json:"accessToken"`
	TokenType   string `json:"tokenType"`
	ExpiresIn   int    `json:"expiresIn"`
}

// Login exchanges credentials for a signed JWT.
//
// POST /api/v1/auth/login
func (h *AuthHandler) Login(c *fiber.Ctx) error {
	ctx := c.UserContext()
	log := logging.FromContext(ctx)

	var req loginRequest
	if err := c.BodyParser(&req); err != nil {
		return apperr.BadRequest("request body must be valid JSON").WithCause(err)
	}

	var details []apperr.FieldError
	if req.Username == "" {
		details = append(details, apperr.FieldError{Field: "username", Message: "is required"})
	}
	if req.Password == "" {
		details = append(details, apperr.FieldError{Field: "password", Message: "is required"})
	}
	if len(details) > 0 {
		return apperr.Validation("credentials are incomplete", details...)
	}

	if err := h.credentials.Verify(req.Username, req.Password); err != nil {
		log.WarnContext(ctx, "failed login attempt", "username", req.Username)
		return err
	}

	token, _, err := h.issuer.Issue(req.Username)
	if err != nil {
		return apperr.Internal("failed to issue token").WithCause(err)
	}

	log.InfoContext(ctx, "successful login", "username", req.Username)

	return respondOK(c, loginResponse{
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   int(h.issuer.TTL().Seconds()),
	})
}
