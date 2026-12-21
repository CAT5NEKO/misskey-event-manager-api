package middleware

import (
	"context"
	"net"
	"net/http"
	"strings"

	"miSchedule/internal/auth"
	"miSchedule/internal/model"

	"github.com/google/uuid"
)

type contextKey string

const (
	UserIDKey contextKey = "user_id"
	AdminKey  contextKey = "is_admin"
)

type UserLookup interface {
	FindByID(id uuid.UUID) (*model.User, error)
}

type InstancePolicy interface {
	IsHostAllowed(host string) bool
}

func AuthMiddleware(jwtManager *auth.JWTManager, users UserLookup, policy InstancePolicy) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				http.Error(w, `{"error":"認証情報がありません"}`, http.StatusUnauthorized)
				return
			}

			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || parts[0] != "Bearer" {
				http.Error(w, `{"error":"認証形式が不正です"}`, http.StatusUnauthorized)
				return
			}

			claims, err := jwtManager.ValidateAccessToken(parts[1])
			if err != nil {
				http.Error(w, `{"error":"トークンが無効か期限切れです"}`, http.StatusUnauthorized)
				return
			}

			userID, err := uuid.Parse(claims.UserID)
			if err != nil {
				http.Error(w, `{"error":"トークン情報が不正です"}`, http.StatusUnauthorized)
				return
			}

			user, err := users.FindByID(userID)
			if err != nil {
				http.Error(w, `{"error":"認証情報の確認に失敗しました"}`, http.StatusInternalServerError)
				return
			}
			if user == nil || !user.IsActive {
				http.Error(w, `{"error":"アカウントが無効です"}`, http.StatusUnauthorized)
				return
			}
			if policy == nil || !policy.IsHostAllowed(user.MisskeyHost) {
				http.Error(w, `{"error":"このインスタンスは利用できません"}`, http.StatusForbidden)
				return
			}

			ctx := context.WithValue(r.Context(), UserIDKey, userID)
			ctx = context.WithValue(ctx, AdminKey, user.IsAdmin)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func OptionalAuthMiddleware(jwtManager *auth.JWTManager, users UserLookup, policy InstancePolicy) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader != "" {
				parts := strings.SplitN(authHeader, " ", 2)
				if len(parts) == 2 && parts[0] == "Bearer" {
					if claims, err := jwtManager.ValidateAccessToken(parts[1]); err == nil {
						if userID, err := uuid.Parse(claims.UserID); err == nil {
							if user, err := users.FindByID(userID); err == nil && user != nil && user.IsActive && policy != nil && policy.IsHostAllowed(user.MisskeyHost) {
								ctx := context.WithValue(r.Context(), UserIDKey, userID)
								ctx = context.WithValue(ctx, AdminKey, user.IsAdmin)
								r = r.WithContext(ctx)
							}
						}
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func AdminOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsAdmin(r) {
			http.Error(w, `{"error":"管理者権限が必要です"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func GetUserID(r *http.Request) (uuid.UUID, error) {
	userID, ok := r.Context().Value(UserIDKey).(uuid.UUID)
	if !ok {
		return uuid.Nil, http.ErrNoCookie
	}
	return userID, nil
}

func IsAdmin(r *http.Request) bool {
	isAdmin, ok := r.Context().Value(AdminKey).(bool)
	return ok && isAdmin
}

func resolveIP(candidate string) string {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return ""
	}
	if ip := net.ParseIP(candidate); ip != nil {
		return ip.String()
	}
	if host, _, err := net.SplitHostPort(candidate); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	return ""
}

func GetIPAddress(r *http.Request) string {
	if v, ok := r.Context().Value(resolvedIPKey).(string); ok && v != "" {
		return v
	}
	return resolveIP(r.RemoteAddr)
}

type resolvedIPContextKey struct{}

var resolvedIPKey = resolvedIPContextKey{}

func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if ip := resolveIP(r.Header.Get("CF-Connecting-IP")); ip != "" {
			return ip
		}
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		for i := len(parts) - 1; i >= 0; i-- {
			if ip := resolveIP(parts[i]); ip != "" {
				return ip
			}
		}
		if ip := resolveIP(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
	}
	if ip := resolveIP(r.RemoteAddr); ip != "" {
		return ip
	}
	return r.RemoteAddr
}

func ResolveClientIP(trustProxy bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r, trustProxy)
			ctx := context.WithValue(r.Context(), resolvedIPKey, ip)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
