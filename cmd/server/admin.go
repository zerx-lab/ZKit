package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/mail"
	"os"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/zerx-lab/zkit/internal/accounts"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/database"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/plugin"
	"github.com/zerx-lab/zkit/internal/plugins"
)

var errSiteInitialized = errors.New("site already initialized; use admin recover")

func runAdmin(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	const usage = "usage: server admin bootstrap --email EMAIL --name NAME | server admin recover --email EMAIL [--name NAME]\nRead the new password as one line from stdin. Stop server replicas before running these commands"
	if len(args) == 0 {
		return errors.New(usage)
	}
	if args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(stdout, usage)
		return err
	}
	bootstrap := args[0] == "bootstrap"
	if !bootstrap && args[0] != "recover" {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	email := flags.String("email", "", "administrator email")
	name := flags.String("name", "", "display name for a new account")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(stdout, usage)
			return err
		}
		return errors.New(usage)
	}
	if flags.NArg() != 0 || (bootstrap && strings.TrimSpace(*name) == "") {
		return errors.New(usage)
	}
	address, err := mail.ParseAddress(*email)
	if err != nil || address.Address != *email {
		return errors.New("a valid bare email address is required")
	}
	password, err := readAdminPassword(stdin)
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	policy := auth.NewPolicy(cfg.Password)
	if err := policy.Validate(password); err != nil {
		return err
	}
	hash, err := auth.Hash(password)
	if err != nil {
		return err
	}
	db, err := database.Open(cfg.DB, cfg.Env)
	if err != nil {
		return err
	}
	if sqlDB, err := db.DB(); err == nil {
		defer func() { _ = sqlDB.Close() }()
	}
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	if bootstrap {
		// The locked check in provisionAdmin remains authoritative. Skip startup
		// writes for an installation already known to contain accounts.
		if db.Migrator().HasTable(&model.User{}) {
			initialized, err := accounts.Initialized(ctx, db)
			if err != nil {
				return err
			}
			if initialized {
				return errSiteInitialized
			}
		}
		plugins.Register()
		if err := database.Migrate(db, plugin.CollectMigrations()); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		if err := database.Seed(db, collectPluginMenus()); err != nil {
			return fmt.Errorf("seed: %w", err)
		}
	}
	userID, err := provisionAdmin(ctx, db, policy, bootstrap, *email, strings.TrimSpace(*name), hash)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "Administrator account %d is ready.\n", userID)
	return err
}

func readAdminPassword(stdin io.Reader) (string, error) {
	if file, ok := stdin.(*os.File); ok {
		info, err := file.Stat()
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		if info.Mode()&os.ModeCharDevice != 0 {
			return "", errors.New("supply the password from a pipe or file on stdin")
		}
	}
	const maxPasswordBytes = 72 // bcrypt maximum
	line, err := bufio.NewReaderSize(stdin, maxPasswordBytes+3).ReadSlice('\n')
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return "", fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
	if len(password) > maxPasswordBytes || errors.Is(err, bufio.ErrBufferFull) {
		return "", errors.New("password must be at most 72 bytes")
	}
	if password == "" {
		return "", errors.New("password is required on stdin")
	}
	return password, nil
}

func provisionAdmin(ctx context.Context, db *gorm.DB, policy *auth.Policy, bootstrap bool, email, name, hash string) (uint64, error) {
	var user model.User
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := accounts.LockAdminMembership(tx); err != nil {
			return err
		}
		initialized, err := accounts.Initialized(ctx, tx)
		if err != nil {
			return err
		}
		if bootstrap && initialized {
			return errSiteInitialized
		}
		if !bootstrap && !initialized {
			return errors.New("site is not initialized; use admin bootstrap")
		}

		var hasRole bool
		if !bootstrap {
			user, err = gorm.G[model.User](tx).Where("email = ?", email).Take(ctx)
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if user.ID != 0 {
				_, err := gorm.G[model.UserRole](tx).Where("user_id = ? AND role_code = ?", user.ID, model.RoleAdmin).Take(ctx)
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				hasRole = err == nil
			}
			if !hasRole {
				active, err := accounts.HasActiveAdmin(tx, 0)
				if err != nil {
					return err
				}
				if active {
					return errors.New("recover an existing administrator while an active administrator remains")
				}
			}
		}

		if user.ID == 0 {
			if name == "" {
				return errors.New("--name is required to create the recovery account")
			}
			user = model.User{Email: email, Name: name, PasswordHash: hash, Status: true}
			if err := accounts.Create(tx, &user); err != nil {
				return err
			}
		} else {
			if err := tx.Model(&user).Updates(map[string]any{"password_hash": hash, "status": true}).Error; err != nil {
				return err
			}
			for _, credentials := range []any{&model.UserSession{}, &model.UserTOTP{}, &model.TOTPRecoveryCode{}, &model.PasswordResetToken{}} {
				if err := tx.Where("user_id = ?", user.ID).Delete(credentials).Error; err != nil {
					return err
				}
			}
		}
		if !hasRole {
			if err := tx.Create(&model.UserRole{UserID: user.ID, RoleCode: model.RoleAdmin}).Error; err != nil {
				return err
			}
		}
		return policy.RecordHistory(ctx, tx, user.ID, hash)
	})
	return user.ID, err
}
