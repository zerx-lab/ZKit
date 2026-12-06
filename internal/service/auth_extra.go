package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/model"
)

// ChangePassword changes the caller's own password and revokes their sessions.
func (s *AuthService) ChangePassword(ctx context.Context, req *connect.Request[zerxv1.ChangePasswordRequest]) (*connect.Response[zerxv1.ChangePasswordResponse], error) {
	claims, ok := auth.ClaimsFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	u, err := gorm.G[model.User](s.db).Where("id = ?", claims.UserID).First(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("user not found"))
	}
	if err := auth.Verify(u.PasswordHash, req.Msg.GetOldPassword()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("原密码错误"))
	}
	if err := s.policy.Validate(req.Msg.GetNewPassword()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.policy.CheckHistory(ctx, s.db, u.ID, req.Msg.GetNewPassword()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	hash, err := auth.Hash(req.Msg.GetNewPassword())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", u.ID).Update("password_hash", hash).Error; err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	_ = s.policy.RecordHistory(ctx, s.db, u.ID, hash)
	if err := s.db.WithContext(ctx).Where("user_id = ?", u.ID).Delete(&model.UserSession{}).Error; err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&zerxv1.ChangePasswordResponse{}), nil
}

// UpdateProfile updates the caller's own profile fields.
func (s *AuthService) UpdateProfile(ctx context.Context, req *connect.Request[zerxv1.UpdateProfileRequest]) (*connect.Response[zerxv1.User], error) {
	claims, ok := auth.ClaimsFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	u, err := gorm.G[model.User](s.db).Where("id = ?", claims.UserID).First(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	avatar, err := s.profileAvatar(ctx, u.ID, u.Avatar, req.Msg.GetAvatar())
	if err != nil {
		return nil, err
	}
	updates := map[string]any{"nickname": req.Msg.GetNickname(), "phone": req.Msg.GetPhone()}
	if avatar != u.Avatar {
		updates["avatar"] = avatar
	}
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", u.ID).Updates(updates).Error; err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	u, err = gorm.G[model.User](s.db).Where("id = ?", u.ID).First(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	roles, err := userRoleCodes(ctx, s.db, u.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	totpOn, _ := userTOTPEnabled(ctx, s.db, u.ID)

	return connect.NewResponse(toProtoUser(u, roles, totpOn, s.media)), nil
}

var (
	errInvalidResetToken  = errors.New("重置链接无效或已过期")
	errTOTPAlreadyEnabled = errors.New("两步验证已启用")
	errInvalidTOTPCode    = errors.New("验证码错误")
)

func (s *AuthService) profileAvatar(ctx context.Context, userID uint64, stored, requested string) (string, error) {
	if requested == "" {
		return "", nil
	}
	key, managed, err := s.media.AvatarReference(requested)
	if err != nil {
		if requested == stored {
			return stored, nil
		}
		return "", connect.NewError(connect.CodeInvalidArgument, err)
	}
	if !managed {
		return key, nil
	}
	// Existing local avatar keys are already signed on read. In contrast, a
	// legacy S3 URL was passed through, so converting it to a key grants a new
	// capability and requires validating the object before re-signing it.
	if key != "" && key == s.media.NormalizeStored(stored) {
		return stored, nil
	}
	if err := s.validateAvatarFile(ctx, userID, key); err != nil {
		if requested == stored && connect.CodeOf(err) == connect.CodeInvalidArgument {
			return stored, nil
		}
		return "", err
	}
	return key, nil
}

func (s *AuthService) validateAvatarFile(ctx context.Context, userID uint64, key string) error {
	invalid := func() error {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("avatar must reference a public or authenticated image you uploaded"))
	}
	f, err := gorm.G[model.File](s.db).Where("key = ? AND uploaded_by = ? AND visibility IN ?", key, userID,
		[]string{model.VisibilityPublic, model.VisibilityAuthenticated}).First(ctx)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid()
	}
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	var want string
	switch strings.ToLower(path.Ext(f.Key)) {
	case ".png":
		want = "image/png"
	case ".jpg", ".jpeg":
		want = "image/jpeg"
	case ".gif":
		want = "image/gif"
	case ".webp":
		want = "image/webp"
	default:
		return invalid()
	}
	declared, _, _ := strings.Cut(f.ContentType, ";")
	if strings.TrimSpace(declared) != want {
		return invalid()
	}
	r, _, err := s.media.Open(ctx, f.Key)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	defer func() { _ = r.Close() }()
	var head [512]byte
	n, err := io.ReadFull(r, head[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return connect.NewError(connect.CodeInternal, err)
	}
	if http.DetectContentType(head[:n]) != want {
		return invalid()
	}
	return nil
}

// RequestPasswordReset emails a reset link. To avoid account enumeration it
// always reports success regardless of whether the email exists.
func (s *AuthService) RequestPasswordReset(ctx context.Context, req *connect.Request[zerxv1.RequestPasswordResetRequest]) (*connect.Response[zerxv1.RequestPasswordResetResponse], error) {
	response := connect.NewResponse(&zerxv1.RequestPasswordResetResponse{})
	if !s.mailer.Enabled() {
		return response, nil
	}

	u, err := gorm.G[model.User](s.db).Where("email = ?", req.Msg.GetEmail()).First(ctx)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			slog.ErrorContext(ctx, "password reset account lookup failed", "err", err)
		}
		return response, nil //nolint:nilerr // enumeration guard
	}

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		slog.ErrorContext(ctx, "password reset token generation failed", "err", err)
		return response, nil //nolint:nilerr // enumeration guard
	}
	token := hex.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(token))
	rec := model.PasswordResetToken{
		TokenHash: hex.EncodeToString(sum[:]),
		UserID:    u.ID,
		ExpiresAt: time.Now().Add(30 * time.Minute),
	}
	if err := s.db.WithContext(ctx).Create(&rec).Error; err != nil {
		slog.ErrorContext(ctx, "password reset token storage failed", "err", err)
		return response, nil //nolint:nilerr // enumeration guard
	}

	domain, _ := s.param.Get(siteDomainKey)
	link := html.EscapeString(domain + "/reset-password?token=" + token)
	body := fmt.Sprintf(`<p>您正在重置密码。请点击以下链接（30 分钟内有效）：</p><p><a href="%s">%s</a></p>`, link, link)
	// The mailer logs delivery failures. The public response is always generic.
	_ = s.mailer.Send(ctx, u.Email, "重置密码", body)

	return response, nil
}

// ConfirmPasswordReset sets a new password using an emailed token.
func (s *AuthService) ConfirmPasswordReset(ctx context.Context, req *connect.Request[zerxv1.ConfirmPasswordResetRequest]) (*connect.Response[zerxv1.ConfirmPasswordResetResponse], error) {
	sum := sha256.Sum256([]byte(req.Msg.GetToken()))
	hashHex := hex.EncodeToString(sum[:])
	rec, err := gorm.G[model.PasswordResetToken](s.db).
		Where("token_hash = ? AND used_at IS NULL AND expires_at > ?", hashHex, time.Now()).First(ctx)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidResetToken)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err := s.policy.Validate(req.Msg.GetNewPassword()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.policy.CheckHistory(ctx, s.db, rec.UserID, req.Msg.GetNewPassword()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	hash, err := auth.Hash(req.Msg.GetNewPassword())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	txErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		claimed := tx.Model(&model.PasswordResetToken{}).
			Where("id = ? AND used_at IS NULL AND expires_at > ?", rec.ID, now).Update("used_at", now)
		if claimed.Error != nil {
			return claimed.Error
		}
		if claimed.RowsAffected == 0 {
			return errInvalidResetToken
		}
		updated := tx.Model(&model.User{}).Where("id = ?", rec.UserID).Update("password_hash", hash)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected == 0 {
			return errInvalidResetToken
		}
		if err := s.policy.RecordHistory(ctx, tx, rec.UserID, hash); err != nil {
			return err
		}
		return tx.Where("user_id = ?", rec.UserID).Delete(&model.UserSession{}).Error
	})
	if errors.Is(txErr, errInvalidResetToken) {
		return nil, connect.NewError(connect.CodeInvalidArgument, txErr)
	}
	if txErr != nil {
		return nil, connect.NewError(connect.CodeInternal, txErr)
	}

	return connect.NewResponse(&zerxv1.ConfirmPasswordResetResponse{}), nil
}

// SetupTotp begins 2FA enrollment for the caller, returning a secret and QR.
func (s *AuthService) SetupTotp(ctx context.Context, _ *connect.Request[zerxv1.SetupTotpRequest]) (*connect.Response[zerxv1.SetupTotpResponse], error) {
	claims, ok := auth.ClaimsFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	u, err := gorm.G[model.User](s.db).Where("id = ?", claims.UserID).First(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("user not found"))
	}
	issuer, _ := s.param.Get(siteNameKey)
	if issuer == "" {
		issuer = "ZKit"
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: issuer, AccountName: u.Email})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err := savePendingTOTP(ctx, s.db, u.ID, key.Secret()); err != nil {
		if errors.Is(err, errTOTPAlreadyEnabled) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	img, err := key.Image(256, 256)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	var buf []byte
	buf, err = encodePNG(img)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf)

	return connect.NewResponse(&zerxv1.SetupTotpResponse{Secret: key.Secret(), QrImageBase64: dataURL}), nil
}

// ActivateTotp confirms 2FA enrollment and returns one-time recovery codes.
func (s *AuthService) ActivateTotp(ctx context.Context, req *connect.Request[zerxv1.ActivateTotpRequest]) (*connect.Response[zerxv1.ActivateTotpResponse], error) {
	claims, ok := auth.ClaimsFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	tt, err := lookupUserTOTP(ctx, s.db, claims.UserID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if tt.UserID == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("请先初始化两步验证"))
	}
	if tt.Enabled {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errTOTPAlreadyEnabled)
	}
	now := time.Now()
	step, ok := matchTOTPStep(tt.Secret, req.Msg.GetCode(), now)
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidTOTPCode)
	}
	codes := make([]string, 0, 8)
	rows := make([]model.TOTPRecoveryCode, 0, 8)
	for i := 0; i < 8; i++ {
		raw := make([]byte, 6)
		if _, err := rand.Read(raw); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		code := hex.EncodeToString(raw)
		codes = append(codes, code)
		h, err := auth.Hash(code)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		rows = append(rows, model.TOTPRecoveryCode{UserID: claims.UserID, CodeHash: h})
	}
	txErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.UserTOTP{}).
			Where("user_id = ? AND enabled = ? AND secret = ? AND last_used_step < ?", claims.UserID, false, tt.Secret, step).
			Updates(map[string]any{"enabled": true, "confirmed_at": now, "last_used_step": step})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errInvalidTOTPCode
		}
		if err := tx.Where("user_id = ?", claims.UserID).Delete(&model.TOTPRecoveryCode{}).Error; err != nil {
			return err
		}
		return tx.CreateInBatches(&rows, 8).Error
	})
	if errors.Is(txErr, errInvalidTOTPCode) {
		return nil, connect.NewError(connect.CodeInvalidArgument, txErr)
	}
	if txErr != nil {
		return nil, connect.NewError(connect.CodeInternal, txErr)
	}

	return connect.NewResponse(&zerxv1.ActivateTotpResponse{RecoveryCodes: codes}), nil
}

// DisableTotp turns off the caller's 2FA after verifying a code.
func (s *AuthService) DisableTotp(ctx context.Context, req *connect.Request[zerxv1.DisableTotpRequest]) (*connect.Response[zerxv1.DisableTotpResponse], error) {
	claims, ok := auth.ClaimsFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	tt, err := lookupUserTOTP(ctx, s.db, claims.UserID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if !tt.Enabled {
		return connect.NewResponse(&zerxv1.DisableTotpResponse{}), nil
	}
	code := req.Msg.GetCode()
	txErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		verified, err := consumeTOTP(ctx, tx, tt, code)
		if err == nil && !verified {
			verified, err = consumeRecoveryCode(ctx, tx, claims.UserID, code)
		}
		if err != nil {
			return err
		}
		if !verified {
			return errInvalidTOTPCode
		}
		res := tx.Where("user_id = ? AND enabled = ? AND secret = ?", claims.UserID, true, tt.Secret).
			Delete(&model.UserTOTP{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errInvalidTOTPCode
		}
		return tx.Where("user_id = ?", claims.UserID).Delete(&model.TOTPRecoveryCode{}).Error
	})
	if errors.Is(txErr, errInvalidTOTPCode) {
		return nil, connect.NewError(connect.CodeInvalidArgument, txErr)
	}
	if txErr != nil {
		return nil, connect.NewError(connect.CodeInternal, txErr)
	}

	return connect.NewResponse(&zerxv1.DisableTotpResponse{}), nil
}
