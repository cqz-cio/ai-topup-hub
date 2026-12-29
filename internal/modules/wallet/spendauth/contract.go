package spendauth

import (
	"context"
	"errors"
	"time"
)

var (
	ErrUnavailable = errors.New("余额确认服务暂不可用，请稍后重试")
	ErrInvalid     = errors.New("余额确认无效或已过期，请重新确认该订单")
	ErrCode        = errors.New("验证码无效或已用，请检查后重试")
	ErrLimited     = errors.New("余额确认次数过多，请稍后再试")
	ErrNoFactor    = errors.New("请先在账户安全中验证绑定邮箱，或联系商城核实账户")
)

type Challenge struct {
	ID        uint      `json:"id"`
	Method    string    `json:"method"`
	ExpiresAt time.Time `json:"expires_at"`
}

type ConfirmationService interface {
	Start(context.Context, string) (Challenge, error)
	Verify(context.Context, string, uint, string) error
}

func CustomerError(err error) string {
	for _, known := range []error{ErrInvalid, ErrNoFactor, ErrCode, ErrLimited} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return ErrUnavailable.Error()
}
