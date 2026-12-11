package handler

import (
	"context"
	"errors"
	"log"

	"github.com/ayushdevani/forgecart/gen"
	"github.com/ayushdevani/forgecart/services/user-service/repository"
	"github.com/ayushdevani/forgecart/services/user-service/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type UserHandler struct {
	gen.UnimplementedUserServiceServer
	svc *service.UserService
}

func NewUserHandler(svc *service.UserService) *UserHandler {
	return &UserHandler{svc: svc}
}

func toStatus(err error) error {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrUserExists):
		return status.Error(codes.AlreadyExists, "user already exists")
	case errors.Is(err, service.ErrInvalidCredentials):
		return status.Error(codes.Unauthenticated, "invalid credentials")
	case errors.Is(err, service.ErrUserNotFound):
		return status.Error(codes.NotFound, "user not found")
	default:
		log.Printf("internal error: %v", err)
		return status.Error(codes.Internal, "internal error")
	}
}

func toProtoUser(u *repository.User) *gen.User {
	return &gen.User{
		Id:        u.ID,
		Email:     u.Email,
		FirstName: u.FirstName,
		LastName:  u.LastName,
		Role:      u.Role,
		CreatedAt: u.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
}

func (h *UserHandler) Register(ctx context.Context, req *gen.RegisterRequest) (*gen.RegisterResponse, error) {
	user, token, err := h.svc.Register(ctx, req.Email, req.Password, req.FirstName, req.LastName)
	if err != nil {
		return nil, toStatus(err)
	}
	return &gen.RegisterResponse{User: toProtoUser(user), Token: token}, nil
}

func (h *UserHandler) Login(ctx context.Context, req *gen.LoginRequest) (*gen.LoginResponse, error) {
	user, token, err := h.svc.Login(ctx, req.Email, req.Password)
	if err != nil {
		return nil, toStatus(err)
	}
	return &gen.LoginResponse{User: toProtoUser(user), Token: token}, nil
}

func (h *UserHandler) ValidateToken(ctx context.Context, req *gen.ValidateTokenRequest) (*gen.ValidateTokenResponse, error) {
	userID, role, err := h.svc.ValidateToken(req.Token)
	if err != nil {
		return &gen.ValidateTokenResponse{Valid: false}, nil
	}
	return &gen.ValidateTokenResponse{Valid: true, UserId: userID, Role: role}, nil
}

func (h *UserHandler) GetUser(ctx context.Context, req *gen.GetUserRequest) (*gen.User, error) {
	user, err := h.svc.GetUser(ctx, req.Id)
	if err != nil {
		return nil, toStatus(err)
	}
	return toProtoUser(user), nil
}
