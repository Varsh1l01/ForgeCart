package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/mail"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/ayushdevani/forgecart/pkg/kafka"
	"github.com/ayushdevani/forgecart/services/user-service/repository"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrUserExists         = errors.New("user already exists")
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidInput       = errors.New("invalid input")
)

const (
	minPasswordLen = 8
	maxPasswordLen = 72 // bcrypt only uses the first 72 bytes
	maxNameLen     = 100
	tokenTTL       = 24 * time.Hour
)

type UserService struct {
	repo        *repository.UserRepository
	jwtSecret   string
	producer    *kafka.Producer
	adminEmails map[string]bool
}

func NewUserService(repo *repository.UserRepository, jwtSecret string, producer *kafka.Producer, adminEmails []string) *UserService {
	admins := map[string]bool{}
	for _, e := range adminEmails {
		if e = NormalizeEmail(e); e != "" {
			admins[e] = true
		}
	}
	return &UserService{repo: repo, jwtSecret: jwtSecret, producer: producer, adminEmails: admins}
}

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

// ValidateRegistration checks registration fields and returns the normalised e-mail.
func ValidateRegistration(email, password, firstName, lastName string) (string, error) {
	email = NormalizeEmail(email)
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 255 {
		return "", invalid("a valid email address is required")
	}
	if len(password) < minPasswordLen || len(password) > maxPasswordLen {
		return "", invalid("password must be between %d and %d characters", minPasswordLen, maxPasswordLen)
	}
	for field, v := range map[string]string{"first_name": firstName, "last_name": lastName} {
		v = strings.TrimSpace(v)
		if v == "" || len(v) > maxNameLen {
			return "", invalid("%s is required (max %d characters)", field, maxNameLen)
		}
	}
	return email, nil
}

func (s *UserService) Register(ctx context.Context, email, password, firstName, lastName string) (*repository.User, string, error) {
	email, err := ValidateRegistration(email, password, firstName, lastName)
	if err != nil {
		return nil, "", err
	}

	if _, err := s.repo.GetByEmail(ctx, email); err == nil {
		return nil, "", ErrUserExists
	} else if !errors.Is(err, repository.ErrNotFound) {
		return nil, "", err
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, "", err
	}

	role := "customer"
	if s.adminEmails[email] {
		role = "admin"
	}

	user := &repository.User{
		Email:     email,
		Password:  string(hashedPassword),
		FirstName: strings.TrimSpace(firstName),
		LastName:  strings.TrimSpace(lastName),
		Role:      role,
	}
	if err := s.repo.Create(ctx, user); err != nil {
		if errors.Is(err, repository.ErrDuplicate) {
			return nil, "", ErrUserExists
		}
		return nil, "", err
	}

	token, err := s.generateToken(user)
	if err != nil {
		return nil, "", err
	}

	if s.producer != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.producer.Publish(ctx, "user.registered", map[string]interface{}{
				"user_id":    user.ID,
				"email":      user.Email,
				"first_name": user.FirstName,
			}); err != nil {
				log.Printf("Failed to publish user.registered event: %v", err)
			}
		}()
	}

	return user, token, nil
}

func (s *UserService) Login(ctx context.Context, email, password string) (*repository.User, string, error) {
	user, err := s.repo.GetByEmail(ctx, NormalizeEmail(email))
	if errors.Is(err, repository.ErrNotFound) {
		return nil, "", ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		return nil, "", ErrInvalidCredentials
	}

	token, err := s.generateToken(user)
	if err != nil {
		return nil, "", err
	}
	return user, token, nil
}

func (s *UserService) ValidateToken(tokenString string) (string, string, error) {
	token, err := jwt.Parse(tokenString, func(*jwt.Token) (interface{}, error) {
		return []byte(s.jwtSecret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		return "", "", errors.New("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return "", "", errors.New("invalid claims")
	}
	userID, _ := claims["user_id"].(string)
	role, _ := claims["role"].(string)
	if userID == "" {
		return "", "", errors.New("invalid claims")
	}
	return userID, role, nil
}

func (s *UserService) GetUser(ctx context.Context, id string) (*repository.User, error) {
	user, err := s.repo.GetByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrUserNotFound
	}
	return user, err
}

func (s *UserService) generateToken(user *repository.User) (string, error) {
	claims := jwt.MapClaims{
		"user_id": user.ID,
		"email":   user.Email,
		"role":    user.Role,
		"iat":     time.Now().Unix(),
		"exp":     time.Now().Add(tokenTTL).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(s.jwtSecret))
}
