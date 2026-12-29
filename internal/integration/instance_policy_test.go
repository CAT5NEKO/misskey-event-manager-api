package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/handler"
	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func resetInstanceState(t *testing.T, db *sql.DB) {
	t.Helper()
	resetDB(t, db)
	if _, err := db.Exec(`TRUNCATE instance_allowlist, instance_blocklist, system_settings, audit_logs, refresh_tokens RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate instance state: %v", err)
	}
}

type instanceTestEnv struct {
	cfg          *config.Config
	userRepo     *repository.UserRepo
	instanceRepo *repository.InstanceRepo
	refreshRepo  *repository.RefreshTokenRepo
	settingRepo  *repository.SettingRepo
	auditRepo    *repository.AuditLogRepo
	jwt          *auth.JWTManager
	authService  *service.AuthService
	adminService *service.AdminService
}

func newInstanceTestEnv(t *testing.T, db *sql.DB, allowedInstances []string, devMode bool) *instanceTestEnv {
	t.Helper()
	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	cfg := &config.Config{
		AllowedInstances: allowedInstances,
		AllowedOrigins:   []string{"http://localhost:3000"},
		DevMode:          devMode,
	}
	userRepo := repository.NewUserRepo(db, tc)
	instanceRepo := repository.NewInstanceRepo(db)
	refreshRepo := repository.NewRefreshTokenRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	auditRepo := repository.NewAuditLogRepo(db)
	jwt := auth.NewJWTManager("instance-access-secret", "instance-refresh-secret")
	authService := service.NewAuthService(
		cfg, userRepo, instanceRepo, refreshRepo, settingRepo, auditRepo,
		auth.NewMiAuthClient(cfg), jwt, auth.NewCSRFStore(), tc,
	)
	adminService := service.NewAdminService(
		cfg, userRepo, repository.NewEventRepo(db), instanceRepo, auditRepo, settingRepo, refreshRepo, repository.NewBrandingRepo(db),
	)
	return &instanceTestEnv{
		cfg: cfg, userRepo: userRepo, instanceRepo: instanceRepo,
		refreshRepo: refreshRepo, settingRepo: settingRepo, auditRepo: auditRepo,
		jwt: jwt, authService: authService, adminService: adminService,
	}
}

func boolPtr(v bool) *bool {
	return &v
}

func TestInstancePolicyModeMatrixAndPreservation(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	if err := runMigrations(db); err != nil {
		t.Fatalf("migrations must be idempotent: %v", err)
	}
	adminID := seedUser(t, db, "instance-admin")
	env := newInstanceTestEnv(t, db, []string{"env-allowed.example"}, false)

	allowEnabled, err := env.adminService.AddInstance("allow-enabled.example", "enabled allow", adminID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("add allow enabled: %v", err)
	}
	allowDisabled, err := env.adminService.AddInstance("allow-disabled.example", "", adminID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("add allow disabled: %v", err)
	}
	if _, err := env.adminService.UpdateInstance(allowDisabled.ID, boolPtr(false), nil, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("disable allow: %v", err)
	}
	if _, err := env.adminService.AddBlockedInstance("block-enabled.example", "", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("add block enabled: %v", err)
	}
	blockDisabled, err := env.adminService.AddBlockedInstance("block-disabled.example", "", adminID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("add block disabled: %v", err)
	}
	if _, err := env.adminService.UpdateBlockedInstance(blockDisabled.ID, boolPtr(false), nil, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("disable block: %v", err)
	}
	if _, err := env.adminService.AddBlockedInstance("env-allowed.example", "", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("add block for env host: %v", err)
	}

	mode, err := env.adminService.GetInstanceMode()
	if err != nil || mode != model.InstanceModeAllowlist {
		t.Fatalf("default mode = %q, err=%v; want allowlist", mode, err)
	}
	allowlistCases := map[string]bool{
		"env-allowed.example":            true,
		"allow-enabled.example":          true,
		"allow-disabled.example":         false,
		"block-enabled.example":          false,
		"block-disabled.example":         false,
		"unknown.example":                false,
		"ALLOW-ENABLED.EXAMPLE":          true,
		"https://allow-enabled.example/": true,
	}
	for host, want := range allowlistCases {
		if got := env.authService.IsHostAllowed(host); got != want {
			t.Errorf("allowlist host %s = %v, want %v", host, got, want)
		}
	}

	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeBlocklist, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("switch to blocklist: %v", err)
	}
	blocklistCases := map[string]bool{
		"env-allowed.example":    false,
		"allow-enabled.example":  true,
		"allow-disabled.example": true,
		"block-enabled.example":  false,
		"block-disabled.example": true,
		"unknown.example":        true,
		"BLOCK-ENABLED.EXAMPLE":  false,
	}
	for host, want := range blocklistCases {
		if got := env.authService.IsHostAllowed(host); got != want {
			t.Errorf("blocklist host %s = %v, want %v", host, got, want)
		}
	}

	allows, err := env.adminService.ListInstances(1, 100)
	if err != nil || allows.TotalCount != 2 || len(allows.Instances) != 2 {
		t.Fatalf("allow list after switch = %d, err=%v; want 2", allows.TotalCount, err)
	}
	blocks, err := env.adminService.ListBlockedInstances(1, 100)
	if err != nil || blocks.TotalCount != 3 || len(blocks.Instances) != 3 {
		t.Fatalf("block list after switch = %d, err=%v; want 3", blocks.TotalCount, err)
	}
	if allows.Instances[0].ID != allowEnabled.ID && allows.Instances[1].ID != allowEnabled.ID {
		t.Errorf("allow entry changed across mode switch")
	}

	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeAllowlist, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("switch back to allowlist: %v", err)
	}
	if !env.authService.IsHostAllowed("env-allowed.example") || !env.authService.IsHostAllowed("allow-enabled.example") {
		t.Error("allowlist hosts must be preserved after switching back")
	}
	if env.authService.IsHostAllowed("allow-disabled.example") {
		t.Error("disabled allow entry became allowed after switching back")
	}
	if env.authService.IsHostAllowed("block-enabled.example") {
		t.Error("block entry must not authorize host in allowlist mode")
	}
}

func TestInstancePolicySettingErrorsFailClosed(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	adminID := seedUser(t, db, "mode-admin")
	env := newInstanceTestEnv(t, db, []string{"env-allowed.example"}, false)

	if _, err := env.adminService.UpdateInstanceMode("bogus", adminID, "127.0.0.1", "ua"); err == nil {
		t.Fatal("invalid mode accepted")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("invalid mode error = %v, want ValidationError", err)
		}
	}

	if err := env.settingRepo.Upsert(model.InstanceModeSettingKey, json.RawMessage(`"unknown"`), adminID); err != nil {
		t.Fatalf("seed invalid mode: %v", err)
	}
	if env.authService.IsHostAllowed("env-allowed.example") {
		t.Error("invalid mode string must deny hosts")
	}
	if err := env.settingRepo.Upsert(model.InstanceModeSettingKey, json.RawMessage(`123`), adminID); err != nil {
		t.Fatalf("seed broken mode: %v", err)
	}
	if env.authService.IsHostAllowed("env-allowed.example") {
		t.Error("broken mode JSON must deny hosts")
	}
	if _, err := db.Exec(`DELETE FROM system_settings WHERE key=$1`, model.InstanceModeSettingKey); err != nil {
		t.Fatalf("delete mode setting: %v", err)
	}
	if !env.authService.IsHostAllowed("env-allowed.example") {
		t.Error("missing mode setting must fall back to allowlist")
	}

	badDB, err := sql.Open("postgres", "postgres://nobody:nobody@127.0.0.1:1/none?sslmode=disable")
	if err != nil {
		t.Fatalf("open bad db: %v", err)
	}
	badDB.Close()
	badEnv := newInstanceTestEnv(t, badDB, []string{"env-allowed.example"}, false)
	if badEnv.authService.IsHostAllowed("env-allowed.example") {
		t.Error("DB error must deny hosts")
	}
}

func TestInstanceValidationDuplicatesProtectionAndInjection(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	adminID := seedUser(t, db, "validation-admin")
	env := newInstanceTestEnv(t, db, nil, false)

	created, err := env.adminService.AddInstance("https://Example.COM/", "desc", adminID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("add normalized host: %v", err)
	}
	if created.Host != "example.com" {
		t.Errorf("stored host = %q, want example.com", created.Host)
	}
	if _, err := env.adminService.AddInstance("example.com", "", adminID, "127.0.0.1", "ua"); err == nil {
		t.Fatal("duplicate allow host accepted")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("duplicate allow error = %v, want ValidationError", err)
		}
	}
	if _, err := env.adminService.AddInstance("EXAMPLE.COM/", "", adminID, "127.0.0.1", "ua"); err == nil {
		t.Fatal("case-insensitive duplicate allow host accepted")
	}

	if _, err := env.adminService.AddBlockedInstance("example.com", "", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("same host in block list should be allowed: %v", err)
	}
	if _, err := env.adminService.AddBlockedInstance("example.com", "", adminID, "127.0.0.1", "ua"); err == nil {
		t.Fatal("duplicate block host accepted")
	}
	if err := env.instanceRepo.Create(&model.InstanceAllow{Host: "example.com", Enabled: true}); !errors.Is(err, repository.ErrInstanceAlreadyExists) {
		t.Errorf("repository duplicate allow error = %v, want ErrInstanceAlreadyExists", err)
	}
	if err := env.instanceRepo.CreateBlock(&model.InstanceBlock{Host: "example.com", Enabled: true}); !errors.Is(err, repository.ErrInstanceAlreadyExists) {
		t.Errorf("repository duplicate block error = %v, want ErrInstanceAlreadyExists", err)
	}

	invalidHosts := []string{
		"", "   ", "example.com/path", "example.com?x=1", "example.com#frag",
		"user@example.com", "example.com:0", "example.com:70000", "example.com:abc",
		"example.com\r\nX-Test: 1", "example..com", ".example.com", "example.com.",
		"-example.com", "example.com\\evil", "localhost:3000/path",
	}
	for _, host := range invalidHosts {
		if _, err := env.adminService.AddInstance(host, "", adminID, "127.0.0.1", "ua"); err == nil {
			t.Errorf("invalid allow host %q accepted", host)
		}
		if _, err := env.adminService.AddBlockedInstance(host, "", adminID, "127.0.0.1", "ua"); err == nil {
			t.Errorf("invalid block host %q accepted", host)
		}
	}

	if _, err := env.adminService.AddInstance("long-desc.example", strings.Repeat("あ", 255), adminID, "127.0.0.1", "ua"); err != nil {
		t.Errorf("255-char description rejected: %v", err)
	}
	if _, err := env.adminService.AddInstance("long-desc2.example", strings.Repeat("あ", 256), adminID, "127.0.0.1", "ua"); err == nil {
		t.Error("256-char description accepted")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("long description error = %v, want ValidationError", err)
		}
	}

	protectionHost := "protected.example"
	if err := env.instanceRepo.Create(&model.InstanceAllow{Host: protectionHost, Enabled: true, Protected: true}); err != nil {
		t.Fatalf("seed protected allow: %v", err)
	}
	protectedInst, err := env.instanceRepo.FindByHost(protectionHost)
	if err != nil || protectedInst == nil {
		t.Fatalf("find protected: %v", err)
	}
	if _, err := env.adminService.UpdateInstance(protectedInst.ID, boolPtr(false), nil, adminID, "127.0.0.1", "ua"); err == nil {
		t.Error("protected allow entry was disabled")
	}
	if err := env.adminService.DeleteInstance(protectedInst.ID, adminID, "127.0.0.1", "ua"); err == nil {
		t.Error("protected allow entry was deleted")
	}
	stillProtected, err := env.instanceRepo.FindByID(protectedInst.ID)
	if err != nil || stillProtected == nil || !stillProtected.Enabled || !stillProtected.Protected {
		t.Errorf("protected entry changed: %+v err=%v", stillProtected, err)
	}

	if _, err := env.adminService.AddBlockedInstance("inject.example", "x'); DROP TABLE instance_blocklist; --", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("store injection-like description: %v", err)
	}
	injected, err := env.instanceRepo.FindBlockByHost("inject.example")
	if err != nil || injected == nil || injected.Description == nil || *injected.Description != "x'); DROP TABLE instance_blocklist; --" {
		t.Errorf("description was not stored literally: %+v err=%v", injected, err)
	}
	var tableCount int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM information_schema.tables WHERE table_name IN ('users','instance_allowlist','instance_blocklist')`,
	).Scan(&tableCount); err != nil || tableCount != 3 {
		t.Errorf("tables after injection payload = %d err=%v", tableCount, err)
	}
	if _, err := env.adminService.AddBlockedInstance("x'; DROP TABLE users; --", "", adminID, "127.0.0.1", "ua"); err == nil {
		t.Error("SQL injection payload host accepted")
	}

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := env.adminService.AddInstance("concurrent.example", "", adminID, "127.0.0.1", "ua")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			var ve *service.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("concurrent duplicate error = %v, want ValidationError", err)
			}
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent duplicate successes = %d, want 1", successes)
	}

	if err := env.adminService.UpdateSettings(map[string]json.RawMessage{
		model.InstanceModeSettingKey: json.RawMessage(`"invalid"`),
	}, adminID, "127.0.0.1", "ua"); err == nil {
		t.Error("generic settings endpoint accepted invalid instance mode")
	}
	if err := env.adminService.UpdateSettings(map[string]json.RawMessage{
		model.InstanceModeSettingKey: json.RawMessage(`"blocklist"`),
	}, adminID, "127.0.0.1", "ua"); err != nil {
		t.Errorf("generic settings endpoint rejected valid instance mode: %v", err)
	}

	var auditCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action LIKE 'instance.%'`).Scan(&auditCount); err != nil || auditCount == 0 {
		t.Errorf("instance audit logs = %d err=%v", auditCount, err)
	}
}

func TestProductionRejectsLocalAndPrivateHosts(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	adminID := seedUser(t, db, "prod-guard-admin")
	env := newInstanceTestEnv(t, db, []string{"localhost:3000", "127.0.0.1:3000", "private.example"}, false)

	for _, host := range []string{
		"localhost:3000", "http://localhost/", "127.0.0.1:3000",
		"10.0.0.1:3000", "192.168.1.1", "169.254.169.254", "0.0.0.0",
	} {
		if env.authService.IsHostAllowed(host) {
			t.Errorf("production allowed local/private host %q", host)
		}
		if _, err := env.authService.Login(host); err == nil {
			t.Errorf("production login with local/private host %q succeeded", host)
		}
	}
	if !env.authService.IsHostAllowed("private.example") {
		t.Error("production rejected public host")
	}
	if _, err := env.authService.Login("private.example"); err != nil {
		t.Errorf("production public login failed: %v", err)
	}
	if _, err := env.adminService.AddInstance("localhost:3000", "", adminID, "127.0.0.1", "ua"); err == nil {
		t.Error("production allowlist accepted localhost")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("production allowlist localhost error = %v, want ValidationError", err)
		}
	}

	devEnv := newInstanceTestEnv(t, db, []string{"localhost:3000"}, true)
	if !devEnv.authService.IsHostAllowed("localhost:3000") {
		t.Error("development rejected localhost")
	}
	if _, err := devEnv.authService.Login("localhost:3000"); err != nil {
		t.Errorf("development localhost login failed: %v", err)
	}
}

func TestInstanceBlocklistProtectsAdminInstances(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	admin1, _ := seedDayUserState(t, db, "protected-admin-1", true, false)
	admin2, _ := seedDayUserState(t, db, "protected-admin-2", true, false)
	regular, _ := seedDayUserState(t, db, "regular-user", true, false)
	if _, err := db.Exec(`UPDATE users SET misskey_host='admin1.example', is_admin=true WHERE id=$1`, admin1); err != nil {
		t.Fatalf("configure admin1: %v", err)
	}
	if _, err := db.Exec(`UPDATE users SET misskey_host='admin2.example', is_admin=true WHERE id=$1`, admin2); err != nil {
		t.Fatalf("configure admin2: %v", err)
	}
	if _, err := db.Exec(`UPDATE users SET misskey_host='regular.example' WHERE id=$1`, regular); err != nil {
		t.Fatalf("configure regular: %v", err)
	}
	env := newInstanceTestEnv(t, db, nil, false)

	for _, host := range []string{"admin1.example", "https://ADMIN1.example/", "admin2.example"} {
		if _, err := env.adminService.AddBlockedInstance(host, "", admin1, "127.0.0.1", "ua"); err == nil {
			t.Errorf("admin host %q was added to reject list", host)
		} else {
			var ve *service.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("admin host %q error = %v, want ValidationError", host, err)
			}
		}
	}
	if row, err := env.instanceRepo.FindBlockByHost("admin1.example"); err != nil || row != nil {
		t.Fatalf("admin host row persisted: %+v err=%v", row, err)
	}
	if _, err := env.adminService.AddBlockedInstance("regular.example", "", admin1, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("regular host rejected: %v", err)
	}

	legacy := &model.InstanceBlock{Host: "admin1.example", Enabled: true}
	if err := env.instanceRepo.CreateBlock(legacy); err != nil {
		t.Fatalf("seed legacy admin block: %v", err)
	}
	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeBlocklist, admin1, "127.0.0.1", "ua"); err == nil {
		t.Fatal("mode switch succeeded while enabled block contained admin host")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("mode switch error = %v, want ValidationError", err)
		}
	}
	mode, err := env.adminService.GetInstanceMode()
	if err != nil || mode != model.InstanceModeAllowlist {
		t.Fatalf("mode after rejected switch = %q err=%v, want allowlist", mode, err)
	}

	storedLegacy, err := env.instanceRepo.FindBlockByID(legacy.ID)
	if err != nil || storedLegacy == nil {
		t.Fatalf("reload legacy block: %v", err)
	}
	if _, err := env.adminService.UpdateBlockedInstance(legacy.ID, boolPtr(false), nil, admin1, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("disabling legacy admin block failed: %v", err)
	}
	if _, err := env.adminService.UpdateBlockedInstance(legacy.ID, boolPtr(true), nil, admin1, "127.0.0.1", "ua"); err == nil {
		t.Fatal("re-enabling legacy admin block succeeded")
	}
	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeBlocklist, admin1, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("mode switch with only disabled admin block failed: %v", err)
	}
}

func TestInstancePaginationAndCrossListFlags(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	adminID := seedUser(t, db, "pagination-admin")
	env := newInstanceTestEnv(t, db, nil, false)

	allowHosts := []string{"a1.example", "a2.example", "a3.example", "a4.example", "a5.example"}
	for _, host := range allowHosts {
		if _, err := env.adminService.AddInstance(host, "", adminID, "127.0.0.1", "ua"); err != nil {
			t.Fatalf("add allow %s: %v", host, err)
		}
	}
	blockHosts := []string{"a2.example", "a5.example", "b1.example"}
	for _, host := range blockHosts {
		if _, err := env.adminService.AddBlockedInstance(host, "", adminID, "127.0.0.1", "ua"); err != nil {
			t.Fatalf("add block %s: %v", host, err)
		}
	}

	allowPage1, err := env.adminService.ListInstances(1, 2)
	if err != nil {
		t.Fatalf("allow page 1: %v", err)
	}
	if allowPage1.TotalCount != 5 || allowPage1.Page != 1 || allowPage1.Limit != 2 || len(allowPage1.Instances) != 2 {
		t.Fatalf("allow page 1 = %+v", allowPage1)
	}
	allowPage2, err := env.adminService.ListInstances(2, 2)
	if err != nil {
		t.Fatalf("allow page 2: %v", err)
	}
	allowPage3, err := env.adminService.ListInstances(3, 2)
	if err != nil {
		t.Fatalf("allow page 3: %v", err)
	}
	allowPage4, err := env.adminService.ListInstances(4, 2)
	if err != nil || allowPage4.TotalCount != 5 || len(allowPage4.Instances) != 0 {
		t.Fatalf("allow page 4 = %+v err=%v", allowPage4, err)
	}
	allAllowIDs := map[uuid.UUID]bool{}
	for _, page := range []*model.PaginatedInstanceAllows{allowPage1, allowPage2, allowPage3} {
		for _, inst := range page.Instances {
			if allAllowIDs[inst.ID] {
				t.Errorf("duplicate allow entry across pages: %s", inst.Host)
			}
			allAllowIDs[inst.ID] = true
		}
	}
	if len(allAllowIDs) != 5 {
		t.Fatalf("allow entries across pages = %d, want 5", len(allAllowIDs))
	}
	if len(allowPage2.Instances) != 2 || len(allowPage3.Instances) != 1 {
		t.Errorf("allow page sizes = %d, %d; want 2, 1", len(allowPage2.Instances), len(allowPage3.Instances))
	}

	allows, err := env.adminService.ListInstances(1, 100)
	if err != nil {
		t.Fatalf("list all allows: %v", err)
	}
	allowFlags := map[string]bool{}
	for _, inst := range allows.Instances {
		allowFlags[inst.Host] = inst.AlsoInOtherList
	}
	for _, host := range []string{"a2.example", "a5.example"} {
		if !allowFlags[host] {
			t.Errorf("allow %s AlsoInOtherList = false, want true", host)
		}
	}
	for _, host := range []string{"a1.example", "a3.example", "a4.example"} {
		if allowFlags[host] {
			t.Errorf("allow %s AlsoInOtherList = true, want false", host)
		}
	}

	blockPage1, err := env.adminService.ListBlockedInstances(1, 2)
	if err != nil {
		t.Fatalf("block page 1: %v", err)
	}
	blockPage2, err := env.adminService.ListBlockedInstances(2, 2)
	if err != nil {
		t.Fatalf("block page 2: %v", err)
	}
	if blockPage1.TotalCount != 3 || len(blockPage1.Instances) != 2 || len(blockPage2.Instances) != 1 {
		t.Fatalf("block pages = total %d, sizes %d/%d", blockPage1.TotalCount, len(blockPage1.Instances), len(blockPage2.Instances))
	}
	blocks, err := env.adminService.ListBlockedInstances(1, 100)
	if err != nil {
		t.Fatalf("list all blocks: %v", err)
	}
	blockFlags := map[string]bool{}
	for _, inst := range blocks.Instances {
		blockFlags[inst.Host] = inst.AlsoInOtherList
	}
	for _, host := range []string{"a2.example", "a5.example"} {
		if !blockFlags[host] {
			t.Errorf("block %s AlsoInOtherList = false, want true", host)
		}
	}
	if blockFlags["b1.example"] {
		t.Error("block b1.example AlsoInOtherList = true, want false")
	}

	defaultPage, err := env.adminService.ListInstances(0, 0)
	if err != nil || defaultPage.Page != 1 || defaultPage.Limit != 20 {
		t.Errorf("default pagination = page %d limit %d err=%v", defaultPage.Page, defaultPage.Limit, err)
	}
	maxPage, err := env.adminService.ListBlockedInstances(1, 1000)
	if err != nil || maxPage.Limit != 100 {
		t.Errorf("max pagination limit = %d err=%v, want 100", maxPage.Limit, err)
	}
}

func TestInstanceModeAdminEndpoints(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	adminID, _ := seedDayUserState(t, db, "instance-api-admin", true, false)
	memberID, _ := seedDayUserState(t, db, "instance-api-member", true, false)
	if _, err := db.Exec(`UPDATE users SET is_admin=true WHERE id=$1`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	env := newInstanceTestEnv(t, db, []string{"misskey.example"}, false)
	adminHandler := handler.NewAdminHandler(env.adminService)
	adminUser, err := env.userRepo.FindByID(adminID)
	if err != nil || adminUser == nil {
		t.Fatalf("load admin: %v", err)
	}
	if _, err := env.userRepo.FindByID(memberID); err != nil {
		t.Fatalf("load member: %v", err)
	}
	adminJWT, err := env.jwt.GenerateAccessToken(*adminUser)
	if err != nil {
		t.Fatalf("admin token: %v", err)
	}
	memberUser, _ := env.userRepo.FindByID(memberID)
	memberJWT, err := env.jwt.GenerateAccessToken(*memberUser)
	if err != nil {
		t.Fatalf("member token: %v", err)
	}

	router := chi.NewRouter()
	router.Use(middleware.AuthMiddleware(env.jwt, env.userRepo, env.authService))
	router.Group(func(r chi.Router) {
		r.Use(middleware.AdminOnly)
		r.Get("/admin/instances", adminHandler.ListInstances)
		r.Post("/admin/instances", adminHandler.AddInstance)
		r.Put("/admin/instances/{id}", adminHandler.UpdateInstance)
		r.Delete("/admin/instances/{id}", adminHandler.DeleteInstance)
		r.Get("/admin/instances/mode", adminHandler.GetInstanceMode)
		r.Put("/admin/instances/mode", adminHandler.UpdateInstanceMode)
		r.Get("/admin/instances/blocklist", adminHandler.ListBlockedInstances)
		r.Post("/admin/instances/blocklist", adminHandler.AddBlockedInstance)
		r.Put("/admin/instances/blocklist/{id}", adminHandler.UpdateBlockedInstance)
		r.Delete("/admin/instances/blocklist/{id}", adminHandler.DeleteBlockedInstance)
	})

	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := call(http.MethodGet, "/admin/instances/mode", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated mode status = %d, want 401", rec.Code)
	}
	if rec := call(http.MethodGet, "/admin/instances/mode", "", memberJWT); rec.Code != http.StatusForbidden {
		t.Errorf("member mode status = %d, want 403", rec.Code)
	}
	if rec := call(http.MethodPost, "/admin/instances/blocklist", `{"host":"blocked.example"}`, memberJWT); rec.Code != http.StatusForbidden {
		t.Errorf("member block add status = %d, want 403", rec.Code)
	}

	rec := call(http.MethodGet, "/admin/instances/mode", "", adminJWT)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"allowlist"`) {
		t.Fatalf("get mode = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPut, "/admin/instances/mode", `{"mode":"invalid"}`, adminJWT); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid mode status = %d, want 400", rec.Code)
	}
	if rec := call(http.MethodPut, "/admin/instances/mode", `{"mode":"blocklist"}`, adminJWT); rec.Code != http.StatusOK {
		t.Errorf("update mode status = %d, want 200", rec.Code)
	}

	if rec := call(http.MethodPost, "/admin/instances/blocklist", `{"host":"bad/path"}`, adminJWT); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid block host status = %d, want 400", rec.Code)
	}
	if rec := call(http.MethodPost, "/admin/instances/blocklist", `{"host":"misskey.example"}`, adminJWT); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "管理者が利用しているインスタンスは拒否リストに登録できません") {
		t.Errorf("self admin host block response = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/admin/instances/blocklist", `{"host":"blocked.example","description":"spam"}`, adminJWT)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add block status = %d %s", rec.Code, rec.Body.String())
	}
	var created model.InstanceBlock
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created block: %v", err)
	}
	if rec := call(http.MethodPost, "/admin/instances/blocklist", `{"host":"BLOCKED.EXAMPLE/"}`, adminJWT); rec.Code != http.StatusBadRequest {
		t.Errorf("duplicate block status = %d, want 400", rec.Code)
	}
	rec = call(http.MethodGet, "/admin/instances/blocklist?page=1&limit=1", "", adminJWT)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"blocked.example"`) {
		t.Errorf("list block = %d %s", rec.Code, rec.Body.String())
	}
	var blockList model.PaginatedInstanceBlocks
	if err := json.Unmarshal(rec.Body.Bytes(), &blockList); err != nil {
		t.Fatalf("decode block list: %v", err)
	}
	if blockList.TotalCount != 1 || blockList.Page != 1 || blockList.Limit != 1 || len(blockList.Instances) != 1 {
		t.Errorf("block list payload = %+v", blockList)
	}
	if rec := call(http.MethodPut, "/admin/instances/blocklist/"+created.ID.String(), `{"enabled":false}`, adminJWT); rec.Code != http.StatusOK {
		t.Errorf("update block status = %d, want 200", rec.Code)
	}
	if rec := call(http.MethodDelete, "/admin/instances/blocklist/"+created.ID.String(), "", adminJWT); rec.Code != http.StatusOK {
		t.Errorf("delete block status = %d, want 200", rec.Code)
	}

	protected := &model.InstanceAllow{Host: "protected.example", Enabled: true, Protected: true}
	if err := env.instanceRepo.Create(protected); err != nil {
		t.Fatalf("seed protected: %v", err)
	}
	rec = call(http.MethodGet, "/admin/instances?page=0&limit=1000", "", adminJWT)
	if rec.Code != http.StatusOK {
		t.Errorf("list allow status = %d", rec.Code)
	}
	var allowList model.PaginatedInstanceAllows
	if err := json.Unmarshal(rec.Body.Bytes(), &allowList); err != nil {
		t.Fatalf("decode allow list: %v", err)
	}
	if allowList.Page != 1 || allowList.Limit != 100 || allowList.TotalCount != 1 || len(allowList.Instances) != 1 {
		t.Errorf("allow list payload = %+v", allowList)
	}
	if rec := call(http.MethodPut, "/admin/instances/"+protected.ID.String(), `{"enabled":false}`, adminJWT); rec.Code != http.StatusBadRequest {
		t.Errorf("disable protected status = %d, want 400", rec.Code)
	}
	if rec := call(http.MethodDelete, "/admin/instances/"+protected.ID.String(), "", adminJWT); rec.Code != http.StatusBadRequest {
		t.Errorf("delete protected status = %d, want 400", rec.Code)
	}
	if rec := call(http.MethodDelete, "/admin/instances/"+uuid.New().String(), "", adminJWT); rec.Code != http.StatusNotFound {
		t.Errorf("delete missing status = %d, want 404", rec.Code)
	}

	var auditCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action='instance.mode.update'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Errorf("mode audit count = %d err=%v, want 1", auditCount, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action LIKE 'instance.block.%'`).Scan(&auditCount); err != nil || auditCount < 3 {
		t.Errorf("block audit count = %d err=%v, want >=3", auditCount, err)
	}
}

func TestInstancePolicyAuthFlowsAndExistingSessionImpact(t *testing.T) {
	db := testDB(t)
	resetInstanceState(t, db)
	adminID := seedUser(t, db, "authflow-admin")
	env := newInstanceTestEnv(t, db, nil, true)
	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeBlocklist, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("set blocklist: %v", err)
	}

	var remoteHits int32
	fakeMisskey := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&remoteHits, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"token":"remote-token","user":{"id":"remote-user","username":"remote","name":"Remote"}}`)
	}))
	defer fakeMisskey.Close()
	remoteHost := strings.TrimPrefix(fakeMisskey.URL, "http://")

	for _, invalid := range []string{"bad/path", "user@example.com", "example.com\r\nX: 1", "x'; DROP TABLE users; --"} {
		if _, err := env.authService.Login(invalid); err == nil {
			t.Errorf("invalid login host %q accepted", invalid)
		}
	}
	if atomic.LoadInt32(&remoteHits) != 0 {
		t.Fatal("invalid login triggered outbound request")
	}

	login, err := env.authService.Login(remoteHost)
	if err != nil {
		t.Fatalf("login before block: %v", err)
	}
	if !strings.HasPrefix(login.MiauthURL, "http://"+remoteHost+"/miauth/") {
		t.Errorf("miauth url = %s", login.MiauthURL)
	}
	if _, err := env.adminService.AddBlockedInstance(remoteHost, "", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("block host after login started: %v", err)
	}
	if _, err := env.authService.Callback(login.SessionID, login.CSRFToken, "127.0.0.1", "ua"); err == nil {
		t.Fatal("callback succeeded after host was blocked")
	}
	if hits := atomic.LoadInt32(&remoteHits); hits != 0 {
		t.Fatalf("blocked callback still contacted Misskey %d times", hits)
	}
	if _, err := env.authService.Login(remoteHost); err == nil {
		t.Fatal("login from blocked host succeeded")
	}

	blockedEntry, err := env.instanceRepo.FindBlockByHost(remoteHost)
	if err != nil || blockedEntry == nil {
		t.Fatalf("find block entry: %v", err)
	}
	if err := env.adminService.DeleteBlockedInstance(blockedEntry.ID, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("unblock host: %v", err)
	}
	login2, err := env.authService.Login(remoteHost)
	if err != nil {
		t.Fatalf("login after unblock: %v", err)
	}
	callbackResp, err := env.authService.Callback(login2.SessionID, login2.CSRFToken, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("callback after unblock: %v", err)
	}
	if callbackResp.User.MisskeyHost != remoteHost {
		t.Errorf("created user host = %q, want %q", callbackResp.User.MisskeyHost, remoteHost)
	}
	if hits := atomic.LoadInt32(&remoteHits); hits != 1 {
		t.Errorf("outbound hits after allowed callback = %d, want 1", hits)
	}

	refreshUserID := seedUser(t, db, "refresh-user")
	if _, err := db.Exec(`UPDATE users SET misskey_host=$1 WHERE id=$2`, "refresh.example", refreshUserID); err != nil {
		t.Fatalf("set refresh user host: %v", err)
	}
	if _, err := env.adminService.AddBlockedInstance("refresh.example", "", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("block refresh host: %v", err)
	}
	familyID := uuid.New().String()
	refreshToken, err := env.jwt.GenerateRefreshToken(refreshUserID, "", familyID)
	if err != nil {
		t.Fatalf("generate refresh token: %v", err)
	}
	if err := env.refreshRepo.Create(refreshUserID, auth.HashToken(refreshToken), familyID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("store refresh token: %v", err)
	}
	if _, err := env.authService.Refresh(refreshToken, "127.0.0.1", "ua"); err == nil {
		t.Fatal("refresh from blocked host succeeded")
	}
	refreshBlockEntry, err := env.instanceRepo.FindBlockByHost("refresh.example")
	if err != nil || refreshBlockEntry == nil {
		t.Fatalf("find refresh block: %v", err)
	}
	if err := env.adminService.DeleteBlockedInstance(refreshBlockEntry.ID, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("unblock refresh host: %v", err)
	}
	if _, err := env.authService.Refresh(refreshToken, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("refresh after unblock failed: %v", err)
	}

	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeAllowlist, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("switch back allowlist: %v", err)
	}
	sessionUserID := seedUser(t, db, "session-user")
	if _, err := db.Exec(`UPDATE users SET misskey_host=$1 WHERE id=$2`, "allowed.example", sessionUserID); err != nil {
		t.Fatalf("set session user host: %v", err)
	}
	if _, err := env.adminService.AddInstance("allowed.example", "", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("allow session host: %v", err)
	}
	sessionUser, err := env.userRepo.FindByID(sessionUserID)
	if err != nil || sessionUser == nil {
		t.Fatalf("load session user: %v", err)
	}
	sessionJWT, err := env.jwt.GenerateAccessToken(*sessionUser)
	if err != nil {
		t.Fatalf("session token: %v", err)
	}

	var userLookups int
	var policyChecks int
	countedUsers := &countingUserLookup{inner: env.userRepo, calls: &userLookups}
	countedPolicy := &countingInstancePolicy{inner: env.authService, calls: &policyChecks}
	protected := middleware.AuthMiddleware(env.jwt, countedUsers, countedPolicy)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	requestWithToken := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		return rec
	}
	if rec := requestWithToken(sessionJWT); rec.Code != http.StatusOK {
		t.Fatalf("existing allowlisted session status = %d, want 200", rec.Code)
	}
	if userLookups != 1 || policyChecks != 1 {
		t.Errorf("lookups=%d policyChecks=%d, want 1 and 1", userLookups, policyChecks)
	}
	if atomic.LoadInt32(&remoteHits) != 1 {
		t.Errorf("middleware must not refetch Misskey, hits=%d", atomic.LoadInt32(&remoteHits))
	}

	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeBlocklist, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("switch blocklist: %v", err)
	}
	if _, err := env.adminService.AddBlockedInstance("allowed.example", "", adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("block session host: %v", err)
	}
	if rec := requestWithToken(sessionJWT); rec.Code != http.StatusForbidden {
		t.Errorf("blocked existing session status = %d, want 403", rec.Code)
	}
	if rec := requestWithToken("invalid-token"); rec.Code != http.StatusUnauthorized {
		t.Errorf("invalid token status = %d, want 401", rec.Code)
	}

	if _, err := env.adminService.UpdateInstanceMode(model.InstanceModeAllowlist, adminID, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("switch allowlist again: %v", err)
	}
	otherUserID := seedUser(t, db, "open-session-user")
	if _, err := db.Exec(`UPDATE users SET misskey_host=$1 WHERE id=$2`, "open.example", otherUserID); err != nil {
		t.Fatalf("set open user host: %v", err)
	}
	otherUser, _ := env.userRepo.FindByID(otherUserID)
	otherJWT, err := env.jwt.GenerateAccessToken(*otherUser)
	if err != nil {
		t.Fatalf("open user token: %v", err)
	}
	if rec := requestWithToken(otherJWT); rec.Code != http.StatusForbidden {
		t.Errorf("non-allowlisted user in allowlist mode status = %d, want 403", rec.Code)
	}
}

type countingUserLookup struct {
	inner middleware.UserLookup
	calls *int
}

func (c *countingUserLookup) FindByID(id uuid.UUID) (*model.User, error) {
	*c.calls++
	return c.inner.FindByID(id)
}

type countingInstancePolicy struct {
	inner middleware.InstancePolicy
	calls *int
}

func (c *countingInstancePolicy) IsHostAllowed(host string) bool {
	*c.calls++
	return c.inner.IsHostAllowed(host)
}
