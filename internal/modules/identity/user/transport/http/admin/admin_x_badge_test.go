package adminuserhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
)

type badgeDirectory struct{ UserDirectory }

func (badgeDirectory) List(UserListFilter) ([]userdomain.User, int64, error) {
	return []userdomain.User{
		{ID: 51, XPricing: true, PasswordHash: "private"},
		{ID: 52, XPricing: false, DisplayName: "X 客户"},
	}, 2, nil
}

type badgeWallets struct{ WalletBalances }

func (badgeWallets) GetBalancesByUserIDs([]uint) (map[uint]money.Amount, error) {
	return nil, nil
}

func TestAdminUserListXCustomerBadge(t *testing.T) {
	h := &AdminHandler{users: badgeDirectory{}, wallets: badgeWallets{}}
	router := gin.New()
	RegisterAdminRoutes(router.Group("/admin"), h)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/users?sort_by=wallet_balance", nil))
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || rec.Code != http.StatusOK || len(payload.Data) != 2 {
		t.Fatalf("unexpected list response: %d %v", rec.Code, err)
	}
	for i, row := range payload.Data {
		if row["is_x_customer"] != (i == 0) || row["id"] != float64(51+i) || row["wallet_balance"] == nil {
			t.Fatalf("invalid badge or row at index %d: %+v", i, row)
		}
		for _, key := range []string{"password_hash", "x_pricing"} {
			if _, leaked := row[key]; leaked {
				t.Errorf("private field in list: %s", key)
			}
		}
	}
}
