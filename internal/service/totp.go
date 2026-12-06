package service

import (
	"context"
	"crypto/subtle"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"

	"github.com/zerx-lab/zkit/internal/model"
)

// totpPeriod mirrors totp.Validate defaults (Period 30, Skew 1, 6 digits, SHA1).
const totpPeriod = 30

var totpOpts = totp.ValidateOpts{
	Period:    totpPeriod,
	Skew:      0, // step-by-step matching below handles the skew window
	Digits:    otp.DigitsSix,
	Algorithm: otp.AlgorithmSHA1,
}

// matchTOTPStep searches the skew window (previous, current, next step) for the
// time-step whose code equals the submitted one. Comparison is constant-time.
// The returned step is unix/30 of the matching window, not of `now`.
func matchTOTPStep(secret, code string, now time.Time) (step int64, ok bool) {
	if len(code) != otp.DigitsSix.Length() {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for _, s := range [3]int64{cur - 1, cur, cur + 1} {
		want, err := totp.GenerateCodeCustom(secret, time.Unix(s*totpPeriod, 0), totpOpts)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

// consumeTOTP validates a code and advances the active factor's last-used step.
// The conditional update rejects replays and enrollment changes after lookup.
func consumeTOTP(ctx context.Context, db *gorm.DB, factor model.UserTOTP, code string) (bool, error) {
	step, ok := matchTOTPStep(factor.Secret, code, time.Now())
	if !ok {
		return false, nil
	}
	res := db.WithContext(ctx).Model(&model.UserTOTP{}).
		Where("user_id = ? AND secret = ? AND enabled = ? AND last_used_step < ?", factor.UserID, factor.Secret, true, step).
		Update("last_used_step", step)
	return res.RowsAffected == 1, res.Error
}
