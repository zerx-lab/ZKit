package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/mailer"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestLoginFailsClosedOnTOTPReadError(t *testing.T) {
	db := newTestDB(t)
	svc := newAuthService(t, db, testAuthCfg())
	seedUser(t, db, "totp-failed@example.com", "password12", "user")
	if err := db.Migrator().DropTable(&model.UserTOTP{}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Login(t.Context(), connect.NewRequest(&zerxv1.LoginRequest{
		Email: "totp-failed@example.com", Password: "password12",
	}))
	if res != nil || connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("Login returned response=%v, error=%v; want no response and Internal", res != nil, err)
	}
}

func TestLoginWithFreshCaptchaAndTOTP(t *testing.T) {
	db := newTestDB(t)
	cfg := config.AuthConfig{CaptchaThreshold: 1, LockThreshold: 5, LockFor: time.Hour}
	svc := newAuthService(t, db, cfg)
	const email = "captcha-totp@example.com"
	seedUser(t, db, email, "password12", "user")
	u := authTestUser(t, db, email)
	secret := seedTOTP(t, svc, u.ID)
	ctx := t.Context()
	if _, err := svc.Login(ctx, connect.NewRequest(&zerxv1.LoginRequest{Email: email, Password: "bad-password"})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("first password failure: %v", err)
	}
	for _, challenge := range []model.CaptchaCode{
		{ID: "password-step", Answer: "12345", ExpiresAt: time.Now().Add(time.Hour)},
		{ID: "totp-step", Answer: "67890", ExpiresAt: time.Now().Add(time.Hour)},
	} {
		if err := db.Create(&challenge).Error; err != nil {
			t.Fatal(err)
		}
	}
	res, err := svc.Login(ctx, connect.NewRequest(&zerxv1.LoginRequest{
		Email: email, Password: "password12", CaptchaId: "password-step", CaptchaCode: "12345",
	}))
	if err != nil || !res.Msg.GetTotpRequired() || res.Msg.GetAccessToken() != "" {
		t.Fatalf("password step did not prompt for a second factor: %v", err)
	}
	res, err = svc.Login(ctx, connect.NewRequest(&zerxv1.LoginRequest{
		Email: email, Password: "password12", CaptchaId: "totp-step", CaptchaCode: "67890",
		TotpCode: codeAt(t, secret, time.Now()),
	}))
	if err != nil || res.Msg.GetAccessToken() == "" {
		t.Fatalf("fresh CAPTCHA and valid TOTP did not sign in: %v", err)
	}
}

func TestSetupTotpKeepsActiveFactor(t *testing.T) {
	db := newTestDB(t)
	svc := newAuthService(t, db, testAuthCfg())
	const email = "totp-enrolled@example.com"
	seedUser(t, db, email, "password12", "user")
	u := authTestUser(t, db, email)
	secret := seedTOTP(t, svc, u.ID)
	ctx := auth.WithClaims(t.Context(), &auth.Claims{UserID: u.ID})
	if res, err := svc.SetupTotp(ctx, connect.NewRequest(&zerxv1.SetupTotpRequest{})); res != nil || connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("SetupTotp with active factor returned response=%v, error=%v", res != nil, err)
	}
	code := codeAt(t, secret, time.Now())
	if res, err := svc.ActivateTotp(ctx, connect.NewRequest(&zerxv1.ActivateTotpRequest{Code: code})); res != nil || connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("ActivateTotp with active factor returned response=%v, error=%v", res != nil, err)
	}
	res, err := svc.Login(ctx, connect.NewRequest(&zerxv1.LoginRequest{Email: email, Password: "password12"}))
	if err != nil || !res.Msg.GetTotpRequired() || res.Msg.GetAccessToken() != "" {
		t.Fatalf("active factor no longer required: %v", err)
	}
	res, err = svc.Login(ctx, connect.NewRequest(&zerxv1.LoginRequest{Email: email, Password: "password12", TotpCode: code}))
	if err != nil || res.Msg.GetAccessToken() == "" {
		t.Fatalf("existing authenticator no longer signs in: %v", err)
	}
}

func TestLoginRequiresRecoveryCodeClaim(t *testing.T) {
	db := newTestDB(t)
	svc := newAuthService(t, db, testAuthCfg())
	const email, code = "recovery@example.com", "abcdef123456"
	seedUser(t, db, email, "password12", "user")
	u := authTestUser(t, db, email)
	seedTOTP(t, svc, u.ID)
	hash, err := auth.Hash(code)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TOTPRecoveryCode{UserID: u.ID, CodeHash: hash}).Error; err != nil {
		t.Fatal(err)
	}
	// Simulate a storage layer that cannot claim the row after reading it.
	if err := db.Exec(`CREATE TRIGGER block_recovery_claim BEFORE UPDATE ON totp_recovery_codes BEGIN SELECT RAISE(IGNORE); END`).Error; err != nil {
		t.Fatal(err)
	}
	login := func() (*connect.Response[zerxv1.LoginResponse], error) {
		return svc.Login(t.Context(), connect.NewRequest(&zerxv1.LoginRequest{
			Email: email, Password: "password12", TotpCode: code,
		}))
	}
	if res, err := login(); res != nil || connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("unclaimed recovery code returned response=%v, error=%v", res != nil, err)
	}
	if err := db.Exec("DROP TRIGGER block_recovery_claim").Error; err != nil {
		t.Fatal(err)
	}
	if res, err := login(); err != nil || res.Msg.GetAccessToken() == "" {
		t.Fatalf("valid recovery code failed: %v", err)
	}
	if res, err := login(); res != nil || connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("used recovery code returned response=%v, error=%v", res != nil, err)
	}
}

func TestRequestPasswordResetWithUnavailableSMTP(t *testing.T) {
	db := newTestDB(t)
	svc := newAuthService(t, db, testAuthCfg())
	const email = "reset@example.com"
	seedUser(t, db, email, "password12", "user")
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	request := func(address string) *zerxv1.RequestPasswordResetResponse {
		t.Helper()
		res, err := svc.RequestPasswordReset(t.Context(), connect.NewRequest(&zerxv1.RequestPasswordResetRequest{Email: address}))
		if err != nil {
			t.Fatalf("password reset request: %v", err)
		}
		return res.Msg
	}

	svc.mailer = mailer.NewMailer(config.SMTPConfig{}, logger)
	disabled := request(email)
	if count, err := gorm.G[model.PasswordResetToken](db).Count(t.Context(), "id"); err != nil || count != 0 {
		t.Fatalf("disabled SMTP created %d reset tokens, err=%v", count, err)
	}
	if strings.Contains(logs.String(), "token=") {
		t.Fatal("disabled SMTP logged the password reset link")
	}

	svc.mailer = mailer.NewMailer(config.SMTPConfig{Enabled: true, FromAddr: "noreply@example.com"}, logger)
	unknown := request("unknown@example.com")
	if strings.Contains(logs.String(), "smtp delivery failed") {
		t.Fatal("requested SMTP delivery for an unknown account")
	}
	known := request(email)
	if !proto.Equal(known, unknown) || !proto.Equal(known, disabled) {
		t.Fatal("responses reveal whether a reset email could be sent")
	}
	if out := logs.String(); !strings.Contains(out, "smtp delivery failed") || strings.Contains(out, "token=") {
		t.Fatal("SMTP failure must be observable without logging the credential")
	}
}

func TestConfirmPasswordResetRequiresTokenClaim(t *testing.T) {
	db := newTestDB(t)
	svc := newAuthService(t, db, testAuthCfg())
	const email, token = "confirm-reset@example.com", "reset-test-token"
	seedUser(t, db, email, "password12", "user")
	u := authTestUser(t, db, email)
	ctx := t.Context()
	if _, err := svc.Login(ctx, connect.NewRequest(&zerxv1.LoginRequest{Email: email, Password: "password12"})); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(token))
	rec := model.PasswordResetToken{TokenHash: hex.EncodeToString(sum[:]), UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER block_reset_claim BEFORE UPDATE ON password_reset_tokens BEGIN SELECT RAISE(IGNORE); END`).Error; err != nil {
		t.Fatal(err)
	}
	confirm := func(password string) error {
		_, err := svc.ConfirmPasswordReset(ctx, connect.NewRequest(&zerxv1.ConfirmPasswordResetRequest{
			Token: token, NewPassword: password,
		}))
		return err
	}
	if err := confirm("rejected-password"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unclaimed token: %v", err)
	}
	if err := auth.Verify(authTestUser(t, db, email).PasswordHash, "password12"); err != nil {
		t.Fatal("password changed without claiming token")
	}
	if err := db.Exec("DROP TRIGGER block_reset_claim").Error; err != nil {
		t.Fatal(err)
	}
	if err := confirm("accepted-password"); err != nil {
		t.Fatalf("valid token: %v", err)
	}
	if sessions, err := gorm.G[model.UserSession](db).Where("user_id = ?", u.ID).Count(ctx, "id"); err != nil || sessions != 0 {
		t.Fatalf("password reset left %d sessions, err=%v", sessions, err)
	}
	if err := confirm("replayed-password"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("replayed token: %v", err)
	}
	if err := auth.Verify(authTestUser(t, db, email).PasswordHash, "accepted-password"); err != nil {
		t.Fatal("accepted password did not survive token reuse attempt")
	}
}

func authTestUser(t *testing.T, db *gorm.DB, email string) model.User {
	t.Helper()
	u, err := gorm.G[model.User](db).Where("email = ?", email).First(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return u
}
