package spendstore

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/identity/emailverification/digest"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/modules/wallet/spendauth"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const lifetime = 5 * time.Minute

type quote struct {
	Scope wallet.SpendScope `json:"scope"`
	Until int64             `json:"until"`
}

func mac(key []byte, purpose, value string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(purpose + "\x00" + value))
	return h.Sum(nil)
}
func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func scopeID(scope wallet.SpendScope) string {
	body, _ := json.Marshal(scope)
	return hash(string(body))
}
func ticket(key []byte, scope wallet.SpendScope, now time.Time) string {
	body, _ := json.Marshal(quote{scope, now.Add(lifetime).Unix()})
	return base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(mac(key, "wallet-quote", string(body)))
}
func openTicket(key []byte, encoded string, actor wallet.SpendActor, now time.Time) (wallet.SpendScope, error) {
	var q quote
	if actor.UserID == 0 || actor.Session == "" || len(encoded) > 2048 {
		return q.Scope, spendauth.ErrInvalid
	}
	parts := strings.Split(encoded, ".")
	if len(parts) != 2 {
		return q.Scope, spendauth.ErrInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return q.Scope, spendauth.ErrInvalid
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(sig, mac(key, "wallet-quote", string(body))) {
		return q.Scope, spendauth.ErrInvalid
	}
	if json.Unmarshal(body, &q) != nil || q.Until <= now.Unix() || q.Scope.UserID != actor.UserID || q.Scope.Session != actor.Session {
		return wallet.SpendScope{}, spendauth.ErrInvalid
	}
	return q.Scope, nil
}

// Authorize runs after locking the wallet, in the same transaction as the debit.
// A later payment failure rolls the approval consumption back with the money.
func Authorize(tx *gorm.DB, scope wallet.SpendScope, encodedKey string) error {
	key, err := digest.Key(encodedKey)
	if err != nil {
		return spendauth.ErrUnavailable
	}
	now := time.Now()
	id := scopeID(scope)
	consumed := tx.Model(&domain.SpendConfirmation{}).Where("user_id=? AND session=? AND scope=? AND approved_at IS NOT NULL AND consumed_at IS NULL AND expires_at>?", scope.UserID, scope.Session, id, now).Updates(map[string]any{"consumed_at": now, "code": ""})
	if consumed.Error != nil {
		return consumed.Error
	}
	if consumed.RowsAffected == 1 {
		return nil
	}
	if consumed.RowsAffected > 1 {
		return spendauth.ErrInvalid
	}

	required := func() error {
		return &wallet.SpendConfirmationRequired{OrderNo: scope.OrderNo, Amount: scope.Amount, Currency: scope.Currency, Ticket: ticket(key, scope, now)}
	}
	amount, err := decimal.NewFromString(scope.Amount)
	if err != nil || !amount.IsPositive() {
		return spendauth.ErrInvalid
	}
	if scope.Currency != "CNY" || amount.GreaterThanOrEqual(decimal.NewFromInt(100)) {
		return required()
	}
	var history struct {
		Known     int64
		SameScope int64
	}
	if err := tx.Model(&domain.SpendConfirmation{}).
		Select("COUNT(*) AS known, COUNT(CASE WHEN scope=? THEN 1 END) AS same_scope", id).
		Where("user_id=? AND session=? AND consumed_at>?", scope.UserID, scope.Session, now.Add(-7*24*time.Hour)).Scan(&history).Error; err != nil {
		return err
	}
	if history.Known == 0 || history.SameScope > 0 {
		return required()
	}
	var recent int64
	if err := tx.Model(&domain.Transaction{}).Where("user_id=? AND type=? AND created_at>=?", scope.UserID, constants.WalletTxnTypeOrderPay, now.Add(-10*time.Minute)).Count(&recent).Error; err != nil {
		return err
	}
	if recent >= 2 {
		return required()
	}
	return nil
}
