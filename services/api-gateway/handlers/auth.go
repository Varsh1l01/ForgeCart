package handlers

import (
	"net/http"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/pkg/middleware"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// RegisterRequest represents the registration payload
type RegisterRequest struct {
	Email     string `json:"email" example:"user@example.com"`
	Password  string `json:"password" example:"password123"`
	FirstName string `json:"first_name" example:"John"`
	LastName  string `json:"last_name" example:"Doe"`
}

// LoginRequest represents the login payload
type LoginRequest struct {
	Email    string `json:"email" example:"user@example.com"`
	Password string `json:"password" example:"password123"`
}

// Register godoc
// @Summary      Register a new user
// @Description  Creates a customer account (or an admin account if the e-mail is listed in ADMIN_EMAILS) and returns a JWT valid for 24 hours. Password must be 8-72 characters.
// @Tags         user-service
// @Accept       json
// @Produce      json
// @Param        request body RegisterRequest true "User registration data"
// @Success      201  {object}  AuthResponseDoc
// @Failure      400  {object}  ErrorResponse "invalid input"
// @Failure      409  {object}  ErrorResponse "user already exists"
// @Router       /api/auth/register [post]
func Register(client gen.UserServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req RegisterRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		resp, err := client.Register(r.Context(), &gen.RegisterRequest{
			Email:     req.Email,
			Password:  req.Password,
			FirstName: req.FirstName,
			LastName:  req.LastName,
		})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusCreated, resp)
	}
}

// Login godoc
// @Summary      Authenticate a user
// @Description  Authenticates user credentials and returns a JWT token
// @Tags         user-service
// @Accept       json
// @Produce      json
// @Param        request body LoginRequest true "User login credentials"
// @Success      200  {object}  AuthResponseDoc
// @Failure      400  {object}  ErrorResponse "invalid request body"
// @Failure      401  {object}  ErrorResponse "invalid credentials"
// @Router       /api/auth/login [post]
func Login(client gen.UserServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req LoginRequest
		if !decodeJSON(w, r, &req, false) {
			return
		}
		resp, err := client.Login(r.Context(), &gen.LoginRequest{Email: req.Email, Password: req.Password})
		if err != nil {
			if status.Code(err) == codes.Unauthenticated {
				writeError(w, http.StatusUnauthorized, "invalid credentials")
				return
			}
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}

// Me godoc
// @Summary      Get my profile
// @Description  Returns the profile of the authenticated user
// @Tags         user-service
// @Produce      json
// @Security     BearerAuth
// @Success      200  {object}  UserDoc
// @Failure      401  {object}  ErrorResponse
// @Router       /api/users/me [get]
func Me(client gen.UserServiceClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := client.GetUser(r.Context(), &gen.GetUserRequest{Id: middleware.GetUserID(r.Context())})
		if err != nil {
			writeGRPCError(w, err)
			return
		}
		writeProto(w, http.StatusOK, resp)
	}
}
