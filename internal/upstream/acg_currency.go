package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"
)

// ELLAIXSHOP's signed valuation gives the denomination but no conversion.
// Its own storefront publishes CNY per unit in this JSON setting.
var acgCurrencySetting = regexp.MustCompile(`setVar\(\s*"CURRENCY"\s*,\s*(\{[^{}]{1,512}\})\s*\)\s*;`)
var acgCurrencyRate = regexp.MustCompile(`^[0-9]{1,8}(\.[0-9]{1,8})?$`)

type acgCurrency struct {
	Code string    `json:"code"`
	Rate acgString `json:"rate"`
}

func (a *ACGFakaAdapter) publishedCurrency(ctx context.Context) (acgCurrency, error) {
	var setting acgCurrency
	if !a.usesEllaixCurrency {
		// Other Shared API installations use the existing connection settings.
		return acgCurrency{Code: "CNY"}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/", nil)
	if err != nil {
		return setting, err
	}
	response, err := a.client.Do(req)
	if err != nil {
		return setting, err
	}
	defer response.Body.Close()
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || response.StatusCode != http.StatusOK || len(raw) > limit {
		return setting, errors.New("supplier currency setting unavailable")
	}
	matches := acgCurrencySetting.FindAllSubmatch(raw, 2)
	if len(matches) != 1 || json.Unmarshal(matches[0][1], &setting) != nil {
		return setting, errors.New("supplier currency setting missing or ambiguous")
	}
	setting.Code = strings.ToUpper(strings.TrimSpace(setting.Code))
	rate, err := decimal.NewFromString(string(setting.Rate))
	if (setting.Code != "USD" && setting.Code != "CNY") || !acgCurrencyRate.MatchString(string(setting.Rate)) ||
		err != nil || !rate.IsPositive() || (setting.Code == "CNY" && !rate.Equal(decimal.NewFromInt(1))) {
		return setting, errors.New("invalid supplier CNY conversion")
	}
	return setting, nil
}
