package main

import (
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/handler"
	"miSchedule/internal/image"
	"miSchedule/internal/middleware"
	"miSchedule/internal/notifier"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"
	"miSchedule/internal/web"
	"miSchedule/static"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

//go:embed migrations/*
var migrationsFS embed.FS

func main() {
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid config: %v", err)
	}

	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("failed to connect to database: %v", err)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		log.Fatalf("failed to ping database: %v", err)
	}
	log.Println("database connected")

	if err := runMigrations(db); err != nil {
		log.Fatalf("failed to run migrations: %v", err)
	}
	log.Println("migrations applied")

	tokenCrypto, err := auth.NewTokenCrypto(cfg.EncryptionKey)
	if err != nil {
		log.Fatalf("failed to init crypto: %v", err)
	}

	jwtManager := auth.NewJWTManager(cfg.JWTSecret, cfg.JWTRefreshSecret)
	csrfStore := auth.NewCSRFStore()
	miauthClient := auth.NewMiAuthClient(cfg)

	userRepo := repository.NewUserRepo(db, tokenCrypto)
	eventRepo := repository.NewEventRepo(db)
	participantRepo := repository.NewParticipantRepo(db)
	availabilityRepo := repository.NewAvailabilityRepo(db)
	instanceRepo := repository.NewInstanceRepo(db)
	auditRepo := repository.NewAuditLogRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	refreshTokenRepo := repository.NewRefreshTokenRepo(db)
	brandingRepo := repository.NewBrandingRepo(db)

	authService := service.NewAuthService(
		cfg, userRepo, instanceRepo, refreshTokenRepo, settingRepo, auditRepo,
		miauthClient, jwtManager, csrfStore, tokenCrypto,
	)

	eventService := service.NewEventService(
		eventRepo, participantRepo, availabilityRepo, userRepo, auditRepo, settingRepo,
	)

	profileService := service.NewProfileService(userRepo, eventRepo, authService)

	adminService := service.NewAdminService(
		cfg, userRepo, eventRepo, instanceRepo, auditRepo, settingRepo, refreshTokenRepo, brandingRepo,
	)

	authHandler := handler.NewAuthHandler(authService)
	eventHandler := handler.NewEventHandler(eventService)
	profileHandler := handler.NewProfileHandler(profileService)
	adminHandler := handler.NewAdminHandler(adminService)
	brandingHandler := handler.NewBrandingHandler(settingRepo, brandingRepo)

	assetsFS, err := fs.Sub(static.FS, "frontend_dist")
	if err != nil {
		log.Fatalf("failed to init frontend assets: %v", err)
	}
	spa, err := web.NewSPA(assetsFS, func(id uuid.UUID) (web.EventOGPMeta, error) {
		title, hasImage, updatedAt, width, height, err := eventService.OGPMeta(id)
		if err != nil {
			return web.EventOGPMeta{}, err
		}
		return web.EventOGPMeta{Title: title, HasImage: hasImage, UpdatedAt: updatedAt, Width: width, Height: height}, nil
	}, func() string {
		return service.ResolveAppName(settingRepo)
	})
	if err != nil {
		log.Printf("warning: frontend not built (SPA serving disabled): %v", err)
		spa = nil
	} else {
		spa.SetBrandingGetter(func() web.BrandingMeta {
			info := service.ResolveBrandingInfo(settingRepo, brandingRepo)
			return web.BrandingMeta{
				Accent:         info.AccentColor,
				Revision:       info.Revision,
				HasCustomImage: info.HasCustomImage,
			}
		})
	}

	adminService.SeedInstances()

	notificationScheduler := notifier.NewNotificationScheduler(
		cfg, eventRepo, participantRepo, availabilityRepo, userRepo, auditRepo,
	)
	notificationScheduler.SetNotificationIconProvider(func() string {
		if cfg.PublicURL == "" {
			return ""
		}
		info := service.ResolveBrandingInfo(settingRepo, brandingRepo)
		if !info.HasCustomImage {
			return ""
		}
		return cfg.PublicURL + service.BrandingIconURL(info.Revision)
	})
	notificationScheduler.Run()

	go expiryLoop(eventRepo)
	go cleanupLoop(adminService, refreshTokenRepo)

	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(middleware.Recovery)
	r.Use(middleware.Logger)
	r.Use(middleware.SecurityHeaders)

	allowedOrigins := cfg.AllowedOrigins
	if cfg.IsDev() {
		allowedOrigins = append(allowedOrigins, "http://localhost:5174", "http://localhost:5175")
	}

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   allowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: !(len(allowedOrigins) == 1 && allowedOrigins[0] == "*"),
		MaxAge:           300,
	}))

	r.Use(middleware.ResolveClientIP(cfg.TrustProxy))

	rateLimiter := middleware.NewRateLimiter()
	r.Use(rateLimiter.GeneralLimit)

	r.Route("/api", func(r chi.Router) {
		r.Get("/app/name", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			json.NewEncoder(w).Encode(map[string]string{"name": service.ResolveAppName(settingRepo)})
		})

		r.Get("/app/config", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			json.NewEncoder(w).Encode(service.BuildAppConfig(settingRepo, brandingRepo))
		})

		r.Get("/app/head", func(w http.ResponseWriter, r *http.Request) {
			info := service.ResolveBrandingInfo(settingRepo, brandingRepo)
			meta := web.BrandingMeta{
				Accent:         info.AccentColor,
				Revision:       info.Revision,
				HasCustomImage: info.HasCustomImage,
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write([]byte(web.BuildAppHead(r, service.ResolveAppName(settingRepo), meta)))
		})

		r.Get("/ogp/events/{id}/image", eventHandler.GetOGPImage)
		r.With(middleware.OptionalAuthMiddleware(jwtManager, userRepo, authService)).Get("/events/{id}", eventHandler.Get)

		r.Group(func(r chi.Router) {
			r.Use(middleware.BodyLimit(1 << 20))
			r.Post("/auth/login", authHandler.Login)
			r.Post("/auth/callback", authHandler.Callback)
			r.Post("/auth/refresh", authHandler.Refresh)
		})

		r.Group(func(r chi.Router) {
			r.Use(middleware.AuthMiddleware(jwtManager, userRepo, authService))

			r.Group(func(r chi.Router) {
				r.Use(middleware.BodyLimit(1 << 20))
				r.Get("/auth/me", authHandler.Me)
				r.Get("/auth/me/profile", authHandler.GetProfileSettings)
				r.Get("/auth/me/profile/misskey", authHandler.GetMisskeyProfile)
				r.Put("/auth/me/profile", authHandler.UpdateProfile)
				r.Put("/auth/me/settings", authHandler.UpdateNotificationSettings)
				r.Post("/auth/revoke", authHandler.Revoke)
				r.Delete("/auth/account", authHandler.DeleteAccount)
			})

			r.Get("/users/{id}/profile", profileHandler.Get)
			r.Get("/users/{id}/profile/events", profileHandler.GetEvents)
			r.Get("/events/{id}/image", eventHandler.GetEventImage)
			r.With(middleware.BodyLimit(image.MaxInputBytes)).Post("/events/{id}/image", eventHandler.UploadImage)
			r.Delete("/events/{id}/image", eventHandler.DeleteImage)

			r.Group(func(r chi.Router) {
				r.Use(middleware.AdminOnly)
				r.Use(rateLimiter.AdminLimit)
				r.Use(middleware.BodyLimit(12 << 20))
				r.Get("/admin/branding", adminHandler.GetBranding)
				r.Put("/admin/branding", adminHandler.UpdateBranding)
			})

			r.Group(func(r chi.Router) {
				r.Use(middleware.BodyLimit(1 << 20))

				r.Get("/events", eventHandler.List)
				r.Get("/events/remaining", eventHandler.GetLimitInfo)
				r.Post("/events", eventHandler.Create)
				r.Put("/events/{id}", eventHandler.Update)
				r.Delete("/events/{id}", eventHandler.Delete)
				r.Post("/events/{id}/join", eventHandler.Join)
				r.Delete("/events/{id}/join", eventHandler.Leave)
				r.Put("/events/{id}/join", eventHandler.Join)
				r.Put("/events/{id}/availability", eventHandler.SaveAvailability)
				r.Post("/events/{id}/finalize", eventHandler.Finalize)

				r.Group(func(r chi.Router) {
					r.Use(middleware.AdminOnly)
					r.Use(rateLimiter.AdminLimit)

					r.Get("/admin/instances", adminHandler.ListInstances)
					r.Post("/admin/instances", adminHandler.AddInstance)
					r.Get("/admin/instances/mode", adminHandler.GetInstanceMode)
					r.Put("/admin/instances/mode", adminHandler.UpdateInstanceMode)
					r.Get("/admin/instances/blocklist", adminHandler.ListBlockedInstances)
					r.Post("/admin/instances/blocklist", adminHandler.AddBlockedInstance)
					r.Put("/admin/instances/blocklist/{id}", adminHandler.UpdateBlockedInstance)
					r.Delete("/admin/instances/blocklist/{id}", adminHandler.DeleteBlockedInstance)
					r.Put("/admin/instances/{id}", adminHandler.UpdateInstance)
					r.Delete("/admin/instances/{id}", adminHandler.DeleteInstance)

					r.Get("/admin/users", adminHandler.ListUsers)
					r.Get("/admin/users/{id}", adminHandler.GetUser)
					r.Delete("/admin/users/{id}", adminHandler.DeleteUser)
					r.Put("/admin/users/{id}/deactivate", adminHandler.DeactivateUser)
					r.Put("/admin/users/{id}/activate", adminHandler.ActivateUser)

					r.Get("/admin/events", adminHandler.ListEvents)
					r.Delete("/admin/events/{id}", adminHandler.DeleteEvent)

					r.Get("/admin/audit-logs", adminHandler.ListAuditLogs)
					r.Get("/admin/settings", adminHandler.GetSettings)
					r.Put("/admin/settings", adminHandler.UpdateSetting)
				})
			})
		})
	})

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	})

	r.Get("/branding/icon", brandingHandler.Icon)
	r.Get("/branding/og-image", brandingHandler.OGImage)
	r.Get("/branding/theme.css", brandingHandler.ThemeCSS)
	r.Get("/favicon.ico", brandingHandler.Favicon)
	r.Get("/manifest.json", brandingHandler.Manifest)

	if spa != nil {
		r.Get("/public/events/{id}", func(w http.ResponseWriter, r *http.Request) {
			eventID, err := uuid.Parse(chi.URLParam(r, "id"))
			if err != nil {
				http.Error(w, "invalid event id", http.StatusBadRequest)
				return
			}
			spa.EventPage(w, r, eventID)
		})
		r.Get("/assets/*", func(w http.ResponseWriter, r *http.Request) {
			spa.AssetsHandler().ServeHTTP(w, r)
		})
		r.NotFound(spa.ServeHTTP)
	}

	addr := ":" + cfg.Port
	log.Printf("server starting on %s", addr)
	srv := &http.Server{
		Addr:              addr,
		Handler:           r,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

func expiryLoop(eventRepo *repository.EventRepo) {
	run := func() {
		count, err := eventRepo.MarkExpired()
		if err != nil {
			log.Printf("expiry check error: %v", err)
			return
		}
		if count > 0 {
			log.Printf("expired %d events to completed", count)
		}
	}

	run()
	ticker := time.NewTicker(5 * time.Minute)
	for range ticker.C {
		run()
	}
}

func cleanupLoop(adminService *service.AdminService, refreshRepo *repository.RefreshTokenRepo) {
	ticker := time.NewTicker(24 * time.Hour)
	for range ticker.C {
		adminService.CleanupAuditLogs()
		refreshRepo.CleanExpired()
	}
}

func runMigrations(db *sql.DB) error {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read migrations dir: %w", err)
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	for _, name := range files {
		content, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		if _, err := db.Exec(string(content)); err != nil {
			return fmt.Errorf("execute migration %s: %w", name, err)
		}
		log.Printf("migration applied: %s", name)
	}
	return nil
}
