package contract

import "errors"

var (
	ErrMarginUnsafe = errors.New("promotion price does not cover cost and fees")
	ErrOverlap      = errors.New("overlapping product promotions")
	ErrMarginCoupon = errors.New("coupon cannot be combined with margin pricing")
	ErrPriceChanged = errors.New("price changed during checkout")
	ErrInvalid      = errors.New("promotion invalid")
	ErrNotFound     = errors.New("promotion not found")
	ErrUpdateFailed = errors.New("promotion update failed")
	ErrDeleteFailed = errors.New("promotion delete failed")
)
