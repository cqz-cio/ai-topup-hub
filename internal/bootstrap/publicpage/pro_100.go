package publicpagewiring

import (
	"context"
	"html"
	"net/url"
	"sort"

	productpresenter "github.com/dujiao-next/internal/modules/catalog/product/transport/presenter"
	"github.com/dujiao-next/internal/platform/http/publicpage"
	"github.com/dujiao-next/internal/platform/publiccontent"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// A selection page has no SKU. Read the same public rows as the catalog, even
// for an empty selection, without resolving or changing individual orders.
func (s *source) pro100Selection(ctx context.Context) (publicpage.Page, error) {
	selection := publiccontent.Pro100()
	links := publiccontent.CatalogLinks(ctx)
	recharge := publiccontent.GPTRecharge().Resolve(links)
	page := publicpage.Page{
		Kind: "category", Path: selection.Path, Title: selection.Title,
		SEOTitle: selection.SEOTitle, SEODescription: selection.SEODescription,
		Summary: selection.Summary, Content: recharge.RewriteLinks(selection.Guide, links),
	}
	type choice struct {
		item  publicpage.Item
		price decimal.Decimal
	}
	var choices []choice
	positions := make(map[string]int)
	for number := 1; recharge.CategorySlug != ""; number++ {
		if err := ctx.Err(); err != nil {
			return publicpage.Page{}, err
		}
		rows, total, err := s.catalogProducts(ctx, "", number, 100)
		if err != nil {
			return publicpage.Page{}, err
		}
		for _, p := range rows {
			title := localized(p.Title)
			if p.Category.Slug != recharge.CategorySlug || p.FulfillmentType != "auto" ||
				p.Slug == "" || "/products/"+p.Slug == page.Path || !publiccontent.IsPro100Title(title) {
				continue
			}
			price, ok := pro100CardPrice(p)
			if !ok {
				continue
			}
			entry := choice{price: price.Decimal, item: publicpage.Item{
				Title: title, Path: "/products/" + url.PathEscape(p.Slug), Price: price.String(),
				Availability: "https://schema.org/InStock",
			}}
			if i, exists := positions[p.Slug]; exists {
				choices[i] = entry
			} else {
				positions[p.Slug] = len(choices)
				choices = append(choices, entry)
			}
		}
		if len(rows) == 0 || int64(number*100) >= total {
			break
		}
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].price.LessThan(choices[j].price) })
	for _, v := range choices {
		page.Items = append(page.Items, v.item)
	}
	if len(page.Items) == 0 {
		page.Content = "<p>" + html.EscapeString(selection.Empty) + "</p>" + page.Content
	}
	return page, nil
}

func pro100Stocked(status string, soldOut bool) bool {
	return !soldOut && (status == "in_stock" || status == "low_stock" || status == "unlimited")
}

// Match the storefront card's public quote. Never infer availability from a
// numeric count: the catalog may mask exact stock. This is display only.
func pro100CardPrice(p productpresenter.Product) (money.Amount, bool) {
	if p.PriceUnavailable || !pro100Stocked(p.StockStatus, p.IsSoldOut) {
		return money.Amount{}, false
	}
	quote := func(base money.Amount, effective, promotion *money.Amount) money.Amount {
		if effective != nil && effective.Decimal.LessThanOrEqual(base.Decimal) {
			return *effective
		}
		if promotion != nil && promotion.Decimal.LessThan(base.Decimal) {
			return *promotion
		}
		return base
	}
	price := quote(p.PriceAmount, p.EffectivePriceAmount, p.PromotionPriceAmount)
	if len(p.SKUs) == 0 {
		return price, !price.Decimal.IsNegative()
	}
	found := false
	for _, sku := range p.SKUs {
		if !sku.IsActive || sku.PriceUnavailable || !pro100Stocked(sku.StockStatus, sku.IsSoldOut) {
			continue
		}
		if len(p.SKUs) > 1 {
			amount := quote(sku.PriceAmount, sku.EffectivePriceAmount, sku.PromotionPriceAmount)
			if amount.Decimal.IsNegative() {
				continue
			}
			if !found || amount.Decimal.LessThan(price.Decimal) {
				price = amount
			}
		}
		found = true
	}
	return price, found && !price.Decimal.IsNegative()
}
